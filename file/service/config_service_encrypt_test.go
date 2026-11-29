package service

import (
	"testing"

	"ecommerce-be/file/service/blobAdapter"
)

// TestS3ConfigEncryptRejectsWrongKeyLength documents the failure mode behind the
// silently-blank access_key_id: helper.Encrypt requires exactly 32 bytes, so a
// 64-character hex ENCRYPTION_KEY (as the docs used to suggest) always fails.
// validateAndEncryptConfig now propagates this instead of discarding it.
func TestS3ConfigEncryptRejectsWrongKeyLength(t *testing.T) {
	cases := []struct {
		name    string
		key     string
		wantErr bool
	}{
		{"64-char hex key (the bug)", "0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef", true},
		{"empty key", "", true},
		{"32-char key", "0123456789abcdef0123456789abcdef", false},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Setenv("ENCRYPTION_KEY", tc.key)

			cfg := &blobAdapter.S3Config{
				AccessKeyID:     "AKIAEXAMPLE",
				SecretAccessKey: "secret",
				Bucket:          "bucket",
				Endpoint:        "https://example.com",
			}

			err := cfg.Encrypt()
			if tc.wantErr && err == nil {
				t.Fatalf("expected Encrypt to fail for %q (len %d)", tc.name, len(tc.key))
			}
			if !tc.wantErr && err != nil {
				t.Fatalf("expected Encrypt to succeed for %q, got %v", tc.name, err)
			}
		})
	}
}
