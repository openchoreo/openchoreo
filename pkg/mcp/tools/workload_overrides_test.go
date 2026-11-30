// Copyright 2026 The OpenChoreo Authors
// SPDX-License-Identifier: Apache-2.0

package tools

import (
	"strings"
	"testing"
)

const (
	fieldContainer = "container"
	fieldKey       = "key"
	fieldValue     = "value"
	fieldValueFrom = "valueFrom"
	testLogLevel   = "debug"
)

func secretKeyRef(name, key string) map[string]interface{} {
	return map[string]interface{}{"secretKeyRef": map[string]interface{}{"name": name, fieldKey: key}}
}

func TestParseWorkloadOverridesValueFrom(t *testing.T) {
	t.Run("env and file entries accept a secretKeyRef", func(t *testing.T) {
		overrides, err := parseWorkloadOverrides(map[string]interface{}{
			fieldContainer: map[string]interface{}{
				"env": []interface{}{
					map[string]interface{}{fieldKey: "LOG_LEVEL", fieldValue: testLogLevel},
					map[string]interface{}{fieldKey: "CLIENT_ID", fieldValueFrom: secretKeyRef("my-app-prod", "client_id")},
				},
				"files": []interface{}{
					map[string]interface{}{
						fieldKey: "creds", "mountPath": "/etc/creds", fieldValueFrom: secretKeyRef("my-app-prod", "creds"),
					},
				},
			},
		})
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}

		env := *overrides.Container.Env
		if len(env) != 2 {
			t.Fatalf("expected 2 env entries, got %d", len(env))
		}
		if env[0].Value == nil || *env[0].Value != testLogLevel || env[0].ValueFrom != nil {
			t.Errorf("expected literal value for LOG_LEVEL, got %+v", env[0])
		}
		if env[1].Value != nil || env[1].ValueFrom == nil || env[1].ValueFrom.SecretKeyRef == nil {
			t.Fatalf("expected secretKeyRef for CLIENT_ID, got %+v", env[1])
		}
		if *env[1].ValueFrom.SecretKeyRef.Name != "my-app-prod" || *env[1].ValueFrom.SecretKeyRef.Key != "client_id" {
			t.Errorf("unexpected secretKeyRef %+v", *env[1].ValueFrom.SecretKeyRef)
		}

		files := *overrides.Container.Files
		if len(files) != 1 || files[0].Value != nil || files[0].ValueFrom == nil ||
			*files[0].ValueFrom.SecretKeyRef.Name != "my-app-prod" || *files[0].ValueFrom.SecretKeyRef.Key != "creds" {
			t.Errorf("unexpected file entry %+v", files)
		}
	})

	invalid := []struct {
		name    string
		entry   map[string]interface{}
		wantErr string
	}{
		{
			name:    "both value and valueFrom",
			entry:   map[string]interface{}{fieldKey: "K", fieldValue: "v", fieldValueFrom: secretKeyRef("s", "k")},
			wantErr: "only one of value or valueFrom",
		},
		{
			name:    "valueFrom is not an object",
			entry:   map[string]interface{}{fieldKey: "K", fieldValueFrom: "s"},
			wantErr: "valueFrom must be an object",
		},
		{
			name: "unsupported valueFrom source",
			entry: map[string]interface{}{fieldKey: "K", fieldValueFrom: map[string]interface{}{
				"configMapKeyRef": map[string]interface{}{"name": "c", fieldKey: "k"},
			}},
			wantErr: `unknown field "configMapKeyRef"`,
		},
		{
			name:    "missing secretKeyRef",
			entry:   map[string]interface{}{fieldKey: "K", fieldValueFrom: map[string]interface{}{}},
			wantErr: "secretKeyRef is required",
		},
		{
			name:    "empty secret name",
			entry:   map[string]interface{}{fieldKey: "K", fieldValueFrom: secretKeyRef("", "k")},
			wantErr: `"name" and "key" are required`,
		},
		{
			name: "extra secretKeyRef field",
			entry: map[string]interface{}{fieldKey: "K", fieldValueFrom: map[string]interface{}{
				"secretKeyRef": map[string]interface{}{"name": "s", fieldKey: "k", fieldValue: "inline"},
			}},
			wantErr: `unknown field "value"`,
		},
	}

	for _, tc := range invalid {
		t.Run("env rejects "+tc.name, func(t *testing.T) {
			_, err := parseWorkloadOverrides(map[string]interface{}{
				fieldContainer: map[string]interface{}{"env": []interface{}{tc.entry}},
			})
			if err == nil || !strings.Contains(err.Error(), tc.wantErr) {
				t.Errorf("expected error containing %q, got %v", tc.wantErr, err)
			}
		})

		t.Run("files rejects "+tc.name, func(t *testing.T) {
			entry := map[string]interface{}{"mountPath": "/etc/f"}
			for k, v := range tc.entry {
				entry[k] = v
			}

			_, err := parseWorkloadOverrides(map[string]interface{}{
				fieldContainer: map[string]interface{}{"files": []interface{}{entry}},
			})
			if err == nil || !strings.Contains(err.Error(), tc.wantErr) {
				t.Errorf("expected error containing %q, got %v", tc.wantErr, err)
			}
		})
	}
}
