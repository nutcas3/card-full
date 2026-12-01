package audit

import "time"

type Event struct {
	ID         string         `json:"id"`
	ActorID    string         `json:"actor_id"`
	Action     string         `json:"action"`
	Resource   string         `json:"resource"`
	ResourceID string         `json:"resource_id"`
	Metadata   map[string]any `json:"metadata,omitempty"`
	OccurredAt time.Time      `json:"occurred_at"`
}

var sensitiveKeys = map[string]struct{}{
	"pan": {}, "cvv": {}, "pin": {}, "pin_block": {}, "password": {}, "secret": {}, "token": {}, "private_key": {},
}

func Redact(metadata map[string]any) map[string]any {
	if metadata == nil {
		return nil
	}
	redacted := make(map[string]any, len(metadata))
	for key, value := range metadata {
		if _, sensitive := sensitiveKeys[key]; sensitive {
			redacted[key] = "[REDACTED]"
			continue
		}
		redacted[key] = value
	}
	return redacted
}
