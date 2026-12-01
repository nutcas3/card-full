package audit

import "testing"

func TestRedactSensitiveMetadata(t *testing.T) {
	metadata := Redact(map[string]any{
		"pan":    "4111111111111111",
		"secret": "value",
		"stan":   "123456",
	})

	if metadata["pan"] != "[REDACTED]" {
		t.Fatalf("expected pan redacted, got %v", metadata["pan"])
	}
	if metadata["secret"] != "[REDACTED]" {
		t.Fatalf("expected secret redacted, got %v", metadata["secret"])
	}
	if metadata["stan"] != "123456" {
		t.Fatalf("expected stan retained, got %v", metadata["stan"])
	}
}
