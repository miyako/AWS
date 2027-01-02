// awskit: a closed catalog of AWS operations behind a one-line JSON protocol.
// argv names the operation only; parameters (and any secrets) arrive on stdin.
package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"sort"
	"strings"
	"time"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/config"
	"github.com/aws/aws-sdk-go-v2/service/sts"
	"github.com/aws/smithy-go"
)

const versionLine = `{"protocol":1,"version":"21.0.2"}`

// Common is accepted by every operation.
type Common struct {
	Profile        string `json:"profile,omitempty"`
	Region         string `json:"region,omitempty"`
	TimeoutSeconds int    `json:"timeoutSeconds,omitempty"`
}

func (c Common) common() Common { return c }

type params interface{ common() Common }

type handler func(raw []byte) (any, error)

type usageError string

func (e usageError) Error() string { return string(e) }

// op decodes parameters strictly and applies the deadline.
func op[P params](run func(context.Context, P) (any, error)) handler {
	return func(raw []byte) (any, error) {
		var p P
		decoder := json.NewDecoder(bytes.NewReader(raw))
		decoder.DisallowUnknownFields()
		if err := decoder.Decode(&p); err != nil {
			return nil, usageError("invalid parameters: " + err.Error())
		}
		if _, err := decoder.Token(); err != io.EOF {
			return nil, usageError("parameters must be a single JSON object")
		}
		seconds := p.common().TimeoutSeconds
		if seconds <= 0 {
			seconds = 25
		}
		if seconds > 3600 {
			return nil, usageError("timeoutSeconds must be at most 3600")
		}
		ctx, cancel := context.WithTimeout(context.Background(), time.Duration(seconds)*time.Second)
		defer cancel()
		return run(ctx, p)
	}
}

// load uses the SDK default chain: environment, shared config, SSO cache, instance role.
// fallbackRegion is used only when neither the caller nor the profile names one.
func load(ctx context.Context, c Common, fallbackRegion string) (aws.Config, error) {
	var options []func(*config.LoadOptions) error
	if c.Profile != "" {
		options = append(options, config.WithSharedConfigProfile(c.Profile))
	}
	if c.Region != "" {
		options = append(options, config.WithRegion(c.Region))
	}
	cfg, err := config.LoadDefaultConfig(ctx, options...)
	if err == nil && cfg.Region == "" {
		cfg.Region = fallbackRegion
	}
	if err == nil && cfg.Region == "" {
		err = usageError("region is required (parameter or profile)")
	}
	return cfg, err
}

// need rejects the first empty value of name/value pairs.
func need(pairs ...string) error {
	for i := 0; i+1 < len(pairs); i += 2 {
		if pairs[i+1] == "" {
			return usageError(pairs[i] + " is required")
		}
	}
	return nil
}

var operations = map[string]handler{}

func init() {
	operations["sts whoami"] = op(func(ctx context.Context, p Common) (any, error) {
		cfg, err := load(ctx, p, "us-east-1")
		if err != nil {
			return nil, err
		}
		out, err := sts.NewFromConfig(cfg).GetCallerIdentity(ctx, &sts.GetCallerIdentityInput{})
		if err != nil {
			return nil, err
		}
		return map[string]any{"account": aws.ToString(out.Account), "arn": aws.ToString(out.Arn), "userId": aws.ToString(out.UserId)}, nil
	})
}

func encode(w io.Writer, value any) error {
	encoder := json.NewEncoder(w)
	encoder.SetEscapeHTML(false)
	return encoder.Encode(value) // exactly one line, LF terminated
}

func fail(stderr io.Writer, err error) int {
	code, message, status := "aws_error", err.Error(), 1
	var usage usageError
	var api smithy.APIError
	switch {
	case errors.As(err, &usage):
		code, status = "invalid_arguments", 2
	case errors.Is(err, context.DeadlineExceeded):
		code = "timeout"
	case errors.As(err, &api):
		code = api.ErrorCode() // message keeps any context wrapped around the API error
	}
	// A struct, not a map: the contract compares bytes and "protocol" must come first.
	_ = encode(stderr, struct {
		Protocol int               `json:"protocol"`
		Error    map[string]string `json:"error"`
	}{1, map[string]string{"code": code, "message": message}})
	return status
}

func run(args []string, stdin io.Reader, stdout, stderr io.Writer) int {
	if len(args) >= 1 && args[0] == "--version" {
		fmt.Fprintln(stdout, versionLine)
		return 0
	}
	if len(args) == 1 && args[0] == "ops" {
		names := make([]string, 0, len(operations))
		for name := range operations {
			names = append(names, name)
		}
		sort.Strings(names)
		_ = encode(stdout, map[string]any{"protocol": 1, "result": names})
		return 0
	}
	handle, known := operations[strings.Join(args, " ")]
	if len(args) != 2 || !known {
		return fail(stderr, usageError("expected <group> <operation>, ops or --version"))
	}
	const limit = 1 << 20
	raw, err := io.ReadAll(io.LimitReader(stdin, limit+1))
	if err != nil || len(raw) > limit {
		return fail(stderr, usageError("cannot read parameters (limit 1 MiB)"))
	}
	if len(bytes.TrimSpace(raw)) == 0 {
		raw = []byte("{}")
	}
	result, err := handle(raw)
	if err != nil {
		return fail(stderr, err)
	}
	if err := encode(stdout, map[string]any{"protocol": 1, "result": result}); err != nil {
		return fail(stderr, err)
	}
	return 0
}

func main() { os.Exit(run(os.Args[1:], os.Stdin, os.Stdout, os.Stderr)) }
