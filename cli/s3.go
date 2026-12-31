package main

import (
	"context"
	"errors"
	"io/fs"
	"mime"
	"os"
	"path"
	"path/filepath"
	"strings"
	"time"

	"github.com/aws/aws-sdk-go-v2/aws"
	tm "github.com/aws/aws-sdk-go-v2/feature/s3/transfermanager"
	"github.com/aws/aws-sdk-go-v2/service/s3"
	"github.com/aws/aws-sdk-go-v2/service/s3/types"
)

func s3Client(ctx context.Context, c Common) (*s3.Client, string, error) {
	cfg, err := load(ctx, c, "")
	if err != nil {
		return nil, "", err
	}
	// A custom endpoint (tests, VPC, S3-compatible store) needs path-style addressing.
	return s3.NewFromConfig(cfg, func(o *s3.Options) { o.UsePathStyle = o.BaseEndpoint != nil }), cfg.Region, nil
}

type objectParams struct {
	Common
	Bucket            string `json:"bucket"`
	Key               string `json:"key,omitempty"`
	Prefix            string `json:"prefix,omitempty"`
	ContinuationToken string `json:"continuationToken,omitempty"`
	MaxKeys           int32  `json:"maxKeys,omitempty"`
	Source            string `json:"source,omitempty"`
	Destination       string `json:"destination,omitempty"`
	CacheControl      string `json:"cacheControl,omitempty"`
	Overwrite         bool   `json:"overwrite,omitempty"`
	ExpiresSeconds    int    `json:"expiresSeconds,omitempty"`
}

// s3Op requires a bucket and builds the client.
func s3Op(run func(context.Context, *s3.Client, string, objectParams) (any, error)) handler {
	return op(func(ctx context.Context, p objectParams) (any, error) {
		if err := need("bucket", p.Bucket); err != nil {
			return nil, err
		}
		client, region, err := s3Client(ctx, p.Common)
		if err != nil {
			return nil, err
		}
		return run(ctx, client, region, p)
	})
}

func createBucket(ctx context.Context, client *s3.Client, region string, p objectParams) (any, error) {
	input := &s3.CreateBucketInput{Bucket: &p.Bucket}
	if region != "us-east-1" {
		input.CreateBucketConfiguration = &types.CreateBucketConfiguration{LocationConstraint: types.BucketLocationConstraint(region)}
	}
	if _, err := client.CreateBucket(ctx, input); err != nil {
		return nil, err
	}
	_, err := client.PutPublicAccessBlock(ctx, &s3.PutPublicAccessBlockInput{Bucket: &p.Bucket,
		PublicAccessBlockConfiguration: &types.PublicAccessBlockConfiguration{
			BlockPublicAcls: aws.Bool(true), BlockPublicPolicy: aws.Bool(true),
			IgnorePublicAcls: aws.Bool(true), RestrictPublicBuckets: aws.Bool(true)}})
	if err != nil {
		return nil, err
	}
	return map[string]string{"bucket": p.Bucket, "region": region}, nil
}

// upload sends one file, or a folder recursively. Symlinks and dot files are skipped
// (except .well-known) so that .env or .git never reach a public site.
func upload(ctx context.Context, client *s3.Client, _ string, p objectParams) (any, error) {
	if !filepath.IsAbs(p.Source) {
		return nil, usageError("source must be an absolute path")
	}
	info, err := os.Stat(p.Source)
	if err != nil {
		return nil, usageError(err.Error())
	}
	manager := tm.New(client)
	uploaded, skipped := []string{}, 0
	send := func(file, key string) error {
		body, err := os.Open(file)
		if err != nil {
			return err
		}
		defer body.Close()
		kind := mime.TypeByExtension(strings.ToLower(filepath.Ext(file)))
		if kind == "" {
			kind = "application/octet-stream"
		}
		_, err = manager.UploadObject(ctx, &tm.UploadObjectInput{Bucket: &p.Bucket, Key: &key, Body: body,
			ContentType: &kind, CacheControl: optional(p.CacheControl)})
		if err == nil {
			uploaded = append(uploaded, key)
		}
		return err
	}
	if !info.IsDir() {
		key := p.Key
		if key == "" {
			key = path.Join(p.Prefix, filepath.Base(p.Source))
		}
		err = send(p.Source, key)
	} else {
		root := filepath.Clean(p.Source)
		err = filepath.WalkDir(root, func(file string, entry fs.DirEntry, walkErr error) error {
			if walkErr != nil {
				return walkErr
			}
			if file != root && strings.HasPrefix(entry.Name(), ".") && entry.Name() != ".well-known" {
				skipped++
				if entry.IsDir() {
					return filepath.SkipDir
				}
				return nil
			}
			if !entry.Type().IsRegular() {
				if !entry.IsDir() {
					skipped++
				}
				return nil
			}
			relative, err := filepath.Rel(root, file)
			if err != nil {
				return err
			}
			return send(file, path.Join(p.Prefix, filepath.ToSlash(relative)))
		})
	}
	if err != nil {
		return nil, errors.Join(errors.New("upload stopped part way"), err)
	}
	return map[string]any{"uploaded": uploaded, "skipped": skipped}, nil
}

// download writes to a temporary file and publishes it only when complete.
func download(ctx context.Context, client *s3.Client, _ string, p objectParams) (any, error) {
	if err := need("key", p.Key); err != nil {
		return nil, err
	}
	if !filepath.IsAbs(p.Destination) {
		return nil, usageError("destination must be an absolute path")
	}
	if _, err := os.Lstat(p.Destination); err == nil && !p.Overwrite {
		return nil, usageError("destination exists; set overwrite")
	}
	file, err := os.CreateTemp(filepath.Dir(p.Destination), ".awskit-*")
	if err != nil {
		return nil, err
	}
	defer os.Remove(file.Name())
	_, err = tm.New(client).DownloadObject(ctx, &tm.DownloadObjectInput{Bucket: &p.Bucket, Key: &p.Key, WriterAt: file})
	if closeErr := file.Close(); err == nil {
		err = closeErr
	}
	if err == nil {
		err = os.Rename(file.Name(), p.Destination)
	}
	if err != nil {
		return nil, err
	}
	return map[string]string{"destination": p.Destination}, nil
}

func init() {
	operations["s3 list-buckets"] = op(func(ctx context.Context, p Common) (any, error) {
		client, _, err := s3Client(ctx, p)
		if err != nil {
			return nil, err
		}
		out, err := client.ListBuckets(ctx, &s3.ListBucketsInput{})
		if err != nil {
			return nil, err
		}
		names := []string{}
		for _, bucket := range out.Buckets {
			names = append(names, aws.ToString(bucket.Name))
		}
		return names, nil
	})
	operations["s3 create-bucket"] = s3Op(createBucket)
	operations["s3 upload"] = s3Op(upload)
	operations["s3 download"] = s3Op(download)
	operations["s3 list"] = s3Op(func(ctx context.Context, client *s3.Client, _ string, p objectParams) (any, error) {
		if p.MaxKeys <= 0 || p.MaxKeys > 1000 {
			p.MaxKeys = 1000
		}
		out, err := client.ListObjectsV2(ctx, &s3.ListObjectsV2Input{Bucket: &p.Bucket, Prefix: optional(p.Prefix),
			MaxKeys: &p.MaxKeys, ContinuationToken: optional(p.ContinuationToken)})
		if err != nil {
			return nil, err
		}
		objects := []map[string]any{}
		for _, object := range out.Contents {
			objects = append(objects, map[string]any{"key": aws.ToString(object.Key), "size": aws.ToInt64(object.Size),
				"modified": aws.ToTime(object.LastModified).UTC().Format(time.RFC3339)})
		}
		return map[string]any{"objects": objects, "nextToken": aws.ToString(out.NextContinuationToken)}, nil
	})
	operations["s3 presign"] = s3Op(func(ctx context.Context, client *s3.Client, _ string, p objectParams) (any, error) {
		if err := need("key", p.Key); err != nil {
			return nil, err
		}
		if p.ExpiresSeconds == 0 {
			p.ExpiresSeconds = 900
		}
		if p.ExpiresSeconds < 1 || p.ExpiresSeconds > 604800 {
			return nil, usageError("expiresSeconds must be 1 to 604800")
		}
		out, err := s3.NewPresignClient(client).PresignGetObject(ctx, &s3.GetObjectInput{Bucket: &p.Bucket, Key: &p.Key},
			s3.WithPresignExpires(time.Duration(p.ExpiresSeconds)*time.Second))
		if err != nil {
			return nil, err
		}
		return map[string]string{"url": out.URL}, nil
	})
}
