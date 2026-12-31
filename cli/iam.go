package main

import (
	"context"
	"encoding/json"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/service/iam"
)

func iamClient(ctx context.Context, c Common) (*iam.Client, error) {
	cfg, err := load(ctx, c, "us-east-1")
	if err != nil {
		return nil, err
	}
	return iam.NewFromConfig(cfg), nil
}

type listRolesParams struct {
	Common
	PathPrefix string `json:"pathPrefix,omitempty"`
	Marker     string `json:"marker,omitempty"`
}

type createRoleParams struct {
	Common
	Name        string          `json:"name"`
	Description string          `json:"description,omitempty"`
	TrustPolicy json.RawMessage `json:"trustPolicy"`
}

type rolePolicyParams struct {
	Common
	RoleName   string          `json:"roleName"`
	PolicyName string          `json:"policyName"`
	Policy     json.RawMessage `json:"policy"`
}

func document(name string, raw json.RawMessage) (string, error) {
	var value map[string]any
	if json.Unmarshal(raw, &value) != nil || value == nil {
		return "", usageError(name + " must be a JSON object")
	}
	return string(raw), nil
}

func optional(value string) *string {
	if value == "" {
		return nil
	}
	return &value
}

func init() {
	operations["iam list-roles"] = op(func(ctx context.Context, p listRolesParams) (any, error) {
		client, err := iamClient(ctx, p.Common)
		if err != nil {
			return nil, err
		}
		out, err := client.ListRoles(ctx, &iam.ListRolesInput{PathPrefix: optional(p.PathPrefix), Marker: optional(p.Marker)})
		if err != nil {
			return nil, err
		}
		roles := []map[string]string{}
		for _, role := range out.Roles {
			roles = append(roles, map[string]string{"name": aws.ToString(role.RoleName), "arn": aws.ToString(role.Arn)})
		}
		return map[string]any{"roles": roles, "nextMarker": aws.ToString(out.Marker)}, nil
	})
	operations["iam create-role"] = op(func(ctx context.Context, p createRoleParams) (any, error) {
		if err := need("name", p.Name); err != nil {
			return nil, err
		}
		trust, err := document("trustPolicy", p.TrustPolicy)
		if err != nil {
			return nil, err
		}
		client, err := iamClient(ctx, p.Common)
		if err != nil {
			return nil, err
		}
		out, err := client.CreateRole(ctx, &iam.CreateRoleInput{RoleName: &p.Name, Description: optional(p.Description), AssumeRolePolicyDocument: &trust})
		if err != nil {
			return nil, err
		}
		return map[string]string{"arn": aws.ToString(out.Role.Arn)}, nil
	})
	operations["iam put-role-policy"] = op(func(ctx context.Context, p rolePolicyParams) (any, error) {
		if err := need("roleName", p.RoleName, "policyName", p.PolicyName); err != nil {
			return nil, err
		}
		policy, err := document("policy", p.Policy)
		if err != nil {
			return nil, err
		}
		client, err := iamClient(ctx, p.Common)
		if err != nil {
			return nil, err
		}
		_, err = client.PutRolePolicy(ctx, &iam.PutRolePolicyInput{RoleName: &p.RoleName, PolicyName: &p.PolicyName, PolicyDocument: &policy})
		if err != nil {
			return nil, err
		}
		return map[string]bool{"saved": true}, nil
	})
}
