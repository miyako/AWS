// TLS certificates (ACM), CDN (CloudFront) and the Route 53 records that connect them.
// Every step is short and repeatable; the caller polls instead of this process waiting.
package main

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/service/acm"
	acmtypes "github.com/aws/aws-sdk-go-v2/service/acm/types"
	"github.com/aws/aws-sdk-go-v2/service/cloudfront"
	cf "github.com/aws/aws-sdk-go-v2/service/cloudfront/types"
	"github.com/aws/aws-sdk-go-v2/service/route53"
	r53 "github.com/aws/aws-sdk-go-v2/service/route53/types"
	"github.com/aws/aws-sdk-go-v2/service/s3"
	"github.com/aws/smithy-go"
)

const (
	cachingOptimized = "658327ea-f89d-4fab-a63d-7e88639e58f6" // AWS managed cache policy
	cloudFrontZone   = "Z2FDTNDATAQYW2"                       // fixed alias zone for CloudFront
)

type certParams struct {
	Common
	Domain           string   `json:"domain,omitempty"`
	AlternativeNames []string `json:"alternativeNames,omitempty"`
	ARN              string   `json:"arn,omitempty"`
	HostedZoneID     string   `json:"hostedZoneId,omitempty"`
}

type cdnParams struct {
	Common
	ID                string   `json:"id,omitempty"`
	Bucket            string   `json:"bucket,omitempty"`
	Aliases           []string `json:"aliases,omitempty"`
	CertificateARN    string   `json:"certificateArn,omitempty"`
	DefaultRootObject string   `json:"defaultRootObject,omitempty"`
	Paths             []string `json:"paths,omitempty"`
	HostedZoneID      string   `json:"hostedZoneId,omitempty"`
	Domain            string   `json:"domain,omitempty"`
}

func digest(parts ...string) string {
	sum := sha256.Sum256([]byte(strings.Join(parts, "\x00")))
	return hex.EncodeToString(sum[:])[:24]
}

// acmClient defaults to us-east-1, the only region CloudFront reads certificates from.
func acmClient(ctx context.Context, c Common) (*acm.Client, error) {
	if c.Region == "" {
		c.Region = "us-east-1"
	}
	cfg, err := load(ctx, c, "")
	if err != nil {
		return nil, err
	}
	return acm.NewFromConfig(cfg), nil
}

func describeCertificate(ctx context.Context, p certParams) (*acmtypes.CertificateDetail, error) {
	if err := need("arn", p.ARN); err != nil {
		return nil, err
	}
	client, err := acmClient(ctx, p.Common)
	if err != nil {
		return nil, err
	}
	out, err := client.DescribeCertificate(ctx, &acm.DescribeCertificateInput{CertificateArn: &p.ARN})
	if err != nil {
		return nil, err
	}
	return out.Certificate, nil
}

func upsert(ctx context.Context, c Common, zone string, changes []r53.Change) error {
	cfg, err := load(ctx, Common{Profile: c.Profile}, "us-east-1")
	if err != nil {
		return err
	}
	_, err = route53.NewFromConfig(cfg).ChangeResourceRecordSets(ctx, &route53.ChangeResourceRecordSetsInput{
		HostedZoneId: &zone, ChangeBatch: &r53.ChangeBatch{Changes: changes}})
	return err
}

func cdnClient(ctx context.Context, c Common) (*cloudfront.Client, error) {
	cfg, err := load(ctx, Common{Profile: c.Profile}, "us-east-1")
	if err != nil {
		return nil, err
	}
	return cloudfront.NewFromConfig(cfg), nil
}

func accessControl(ctx context.Context, client *cloudfront.Client, name string) (string, error) {
	out, err := client.CreateOriginAccessControl(ctx, &cloudfront.CreateOriginAccessControlInput{
		OriginAccessControlConfig: &cf.OriginAccessControlConfig{Name: &name,
			OriginAccessControlOriginType: cf.OriginAccessControlOriginTypesS3,
			SigningBehavior:               cf.OriginAccessControlSigningBehaviorsAlways,
			SigningProtocol:               cf.OriginAccessControlSigningProtocolsSigv4}})
	if err == nil {
		return aws.ToString(out.OriginAccessControl.Id), nil
	}
	var exists *cf.OriginAccessControlAlreadyExists
	if !errors.As(err, &exists) {
		return "", err
	}
	var marker *string
	for {
		list, err := client.ListOriginAccessControls(ctx, &cloudfront.ListOriginAccessControlsInput{Marker: marker})
		if err != nil {
			return "", err
		}
		for _, item := range list.OriginAccessControlList.Items {
			if aws.ToString(item.Name) == name {
				return aws.ToString(item.Id), nil
			}
		}
		if marker = list.OriginAccessControlList.NextMarker; aws.ToString(marker) == "" {
			return "", exists
		}
	}
}

// mergePolicy adds or replaces our statement and keeps every other one.
func mergePolicy(existing, bucket, distributionARN string) (string, error) {
	policy := map[string]any{"Version": "2012-10-17"}
	if existing != "" {
		if err := json.Unmarshal([]byte(existing), &policy); err != nil {
			return "", err
		}
	}
	sid := "AwsKitCloudFront" + digest(distributionARN)
	statements, ok := policy["Statement"].([]any)
	if single, one := policy["Statement"].(map[string]any); one {
		statements = []any{single}
	} else if !ok && policy["Statement"] != nil {
		return "", errors.New("unrecognized bucket policy; not modified")
	}
	statements = slices.DeleteFunc(statements, func(s any) bool {
		m, _ := s.(map[string]any)
		return m["Sid"] == sid
	})
	policy["Statement"] = append(statements, map[string]any{
		"Sid": sid, "Effect": "Allow", "Principal": map[string]string{"Service": "cloudfront.amazonaws.com"},
		"Action": "s3:GetObject", "Resource": "arn:aws:s3:::" + bucket + "/*",
		"Condition": map[string]any{"StringEquals": map[string]string{"AWS:SourceArn": distributionARN}}})
	data, err := json.Marshal(policy)
	return string(data), err
}

func allow(ctx context.Context, client *s3.Client, bucket, distributionARN string) error {
	existing := ""
	out, err := client.GetBucketPolicy(ctx, &s3.GetBucketPolicyInput{Bucket: &bucket})
	var api smithy.APIError
	switch {
	case err == nil:
		existing = aws.ToString(out.Policy)
	case !errors.As(err, &api) || api.ErrorCode() != "NoSuchBucketPolicy":
		return err // never overwrite a policy we could not read
	}
	policy, err := mergePolicy(existing, bucket, distributionARN)
	if err != nil {
		return err
	}
	_, err = client.PutBucketPolicy(ctx, &s3.PutBucketPolicyInput{Bucket: &bucket, Policy: &policy})
	return err
}

func createDistribution(ctx context.Context, p cdnParams) (any, error) {
	if err := need("bucket", p.Bucket); err != nil {
		return nil, err
	}
	if len(p.Aliases) > 0 && !strings.HasPrefix(p.CertificateARN, "arn:aws:acm:us-east-1:") {
		return nil, usageError("aliases need an ACM certificateArn in us-east-1")
	}
	buckets, region, err := s3Client(ctx, p.Common)
	if err != nil {
		return nil, err
	}
	client, err := cdnClient(ctx, p.Common)
	if err != nil {
		return nil, err
	}
	control, err := accessControl(ctx, client, "awskit-"+digest(p.Bucket))
	if err != nil {
		return nil, err
	}
	if p.DefaultRootObject == "" {
		p.DefaultRootObject = "index.html"
	}
	origin := "s3"
	certificate := &cf.ViewerCertificate{CloudFrontDefaultCertificate: aws.Bool(true)}
	if p.CertificateARN != "" {
		certificate = &cf.ViewerCertificate{ACMCertificateArn: &p.CertificateARN, SSLSupportMethod: cf.SSLSupportMethodSniOnly,
			MinimumProtocolVersion: cf.MinimumProtocolVersionTLSv122021}
	}
	out, err := client.CreateDistribution(ctx, &cloudfront.CreateDistributionInput{DistributionConfig: &cf.DistributionConfig{
		CallerReference: aws.String("awskit-" + digest(append([]string{p.Bucket}, p.Aliases...)...)),
		Comment:         aws.String("awskit " + p.Bucket), Enabled: aws.Bool(true),
		DefaultRootObject: &p.DefaultRootObject, ViewerCertificate: certificate,
		Aliases: &cf.Aliases{Quantity: aws.Int32(int32(len(p.Aliases))), Items: p.Aliases},
		Origins: &cf.Origins{Quantity: aws.Int32(1), Items: []cf.Origin{{Id: &origin,
			DomainName:            aws.String(fmt.Sprintf("%s.s3.%s.amazonaws.com", p.Bucket, region)),
			OriginAccessControlId: &control, S3OriginConfig: &cf.S3OriginConfig{OriginAccessIdentity: aws.String("")}}}},
		DefaultCacheBehavior: &cf.DefaultCacheBehavior{TargetOriginId: &origin, CachePolicyId: aws.String(cachingOptimized),
			ViewerProtocolPolicy: cf.ViewerProtocolPolicyRedirectToHttps, Compress: aws.Bool(true)},
	}})
	if err != nil {
		return nil, err
	}
	id, arn := aws.ToString(out.Distribution.Id), aws.ToString(out.Distribution.ARN)
	if err := allow(ctx, buckets, p.Bucket, arn); err != nil {
		return nil, fmt.Errorf("distribution %s was created but the bucket policy was not updated: %w", id, err)
	}
	return map[string]string{"id": id, "arn": arn, "domainName": aws.ToString(out.Distribution.DomainName),
		"status": aws.ToString(out.Distribution.Status)}, nil
}

func init() {
	operations["cert request"] = op(func(ctx context.Context, p certParams) (any, error) {
		if err := need("domain", p.Domain); err != nil {
			return nil, err
		}
		client, err := acmClient(ctx, p.Common)
		if err != nil {
			return nil, err
		}
		out, err := client.RequestCertificate(ctx, &acm.RequestCertificateInput{DomainName: &p.Domain,
			SubjectAlternativeNames: p.AlternativeNames, ValidationMethod: acmtypes.ValidationMethodDns,
			IdempotencyToken: aws.String(digest(append([]string{p.Domain}, p.AlternativeNames...)...))})
		if err != nil {
			return nil, err
		}
		return map[string]string{"arn": aws.ToString(out.CertificateArn)}, nil
	})
	operations["cert status"] = op(func(ctx context.Context, p certParams) (any, error) {
		detail, err := describeCertificate(ctx, p)
		if err != nil {
			return nil, err
		}
		records := []map[string]string{}
		for _, v := range detail.DomainValidationOptions {
			if r := v.ResourceRecord; r != nil {
				records = append(records, map[string]string{"domain": aws.ToString(v.DomainName),
					"name": aws.ToString(r.Name), "type": string(r.Type), "value": aws.ToString(r.Value)})
			}
		}
		return map[string]any{"status": string(detail.Status), "validationRecords": records}, nil
	})
	operations["cert validate-dns"] = op(func(ctx context.Context, p certParams) (any, error) {
		if err := need("hostedZoneId", p.HostedZoneID); err != nil {
			return nil, err
		}
		detail, err := describeCertificate(ctx, p)
		if err != nil {
			return nil, err
		}
		changes, seen := []r53.Change{}, map[string]bool{}
		for _, v := range detail.DomainValidationOptions {
			r := v.ResourceRecord
			if r == nil || seen[aws.ToString(r.Name)] {
				continue // a wildcard and its apex share one record
			}
			seen[aws.ToString(r.Name)] = true
			changes = append(changes, r53.Change{Action: r53.ChangeActionUpsert, ResourceRecordSet: &r53.ResourceRecordSet{
				Name: r.Name, Type: r53.RRType(r.Type), TTL: aws.Int64(300),
				ResourceRecords: []r53.ResourceRecord{{Value: r.Value}}}})
		}
		if len(changes) == 0 {
			return nil, errors.New("validation records are not ready yet; retry in a few seconds")
		}
		if err := upsert(ctx, p.Common, p.HostedZoneID, changes); err != nil {
			return nil, err
		}
		return map[string]int{"records": len(changes)}, nil
	})
	operations["cdn create"] = op(createDistribution)
	operations["cdn allow-bucket"] = op(func(ctx context.Context, p cdnParams) (any, error) {
		if err := need("id", p.ID, "bucket", p.Bucket); err != nil {
			return nil, err
		}
		client, err := cdnClient(ctx, p.Common)
		if err != nil {
			return nil, err
		}
		out, err := client.GetDistribution(ctx, &cloudfront.GetDistributionInput{Id: &p.ID})
		if err != nil {
			return nil, err
		}
		buckets, _, err := s3Client(ctx, p.Common)
		if err != nil {
			return nil, err
		}
		if err := allow(ctx, buckets, p.Bucket, aws.ToString(out.Distribution.ARN)); err != nil {
			return nil, err
		}
		return map[string]bool{"saved": true}, nil
	})
	operations["cdn status"] = op(func(ctx context.Context, p cdnParams) (any, error) {
		if err := need("id", p.ID); err != nil {
			return nil, err
		}
		client, err := cdnClient(ctx, p.Common)
		if err != nil {
			return nil, err
		}
		out, err := client.GetDistribution(ctx, &cloudfront.GetDistributionInput{Id: &p.ID})
		if err != nil {
			return nil, err
		}
		return map[string]string{"status": aws.ToString(out.Distribution.Status), "domainName": aws.ToString(out.Distribution.DomainName)}, nil
	})
	operations["cdn invalidate"] = op(func(ctx context.Context, p cdnParams) (any, error) {
		if err := need("id", p.ID); err != nil {
			return nil, err
		}
		client, err := cdnClient(ctx, p.Common)
		if err != nil {
			return nil, err
		}
		if len(p.Paths) == 0 {
			p.Paths = []string{"/*"}
		}
		out, err := client.CreateInvalidation(ctx, &cloudfront.CreateInvalidationInput{DistributionId: &p.ID,
			InvalidationBatch: &cf.InvalidationBatch{CallerReference: aws.String(time.Now().UTC().Format(time.RFC3339Nano)),
				Paths: &cf.Paths{Quantity: aws.Int32(int32(len(p.Paths))), Items: p.Paths}}})
		if err != nil {
			return nil, err
		}
		return map[string]string{"invalidationId": aws.ToString(out.Invalidation.Id)}, nil
	})
	operations["cdn dns"] = op(func(ctx context.Context, p cdnParams) (any, error) {
		if err := need("id", p.ID, "domain", p.Domain, "hostedZoneId", p.HostedZoneID); err != nil {
			return nil, err
		}
		client, err := cdnClient(ctx, p.Common)
		if err != nil {
			return nil, err
		}
		out, err := client.GetDistribution(ctx, &cloudfront.GetDistributionInput{Id: &p.ID})
		if err != nil {
			return nil, err
		}
		aliases := out.Distribution.DistributionConfig.Aliases
		if aliases == nil || !slices.Contains(aliases.Items, p.Domain) {
			return nil, usageError("domain is not an alias of this distribution")
		}
		changes := []r53.Change{}
		for _, kind := range []r53.RRType{r53.RRTypeA, r53.RRTypeAaaa} {
			changes = append(changes, r53.Change{Action: r53.ChangeActionUpsert, ResourceRecordSet: &r53.ResourceRecordSet{
				Name: &p.Domain, Type: kind, AliasTarget: &r53.AliasTarget{
					HostedZoneId: aws.String(cloudFrontZone), DNSName: out.Distribution.DomainName}}})
		}
		if err := upsert(ctx, p.Common, p.HostedZoneID, changes); err != nil {
			return nil, err
		}
		return map[string]string{"domain": p.Domain, "target": aws.ToString(out.Distribution.DomainName)}, nil
	})
}
