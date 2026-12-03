package platformhttp_test

import (
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"full_card/internal/platformhttp"
)

func TestRateLimiterThrottlesAfterCapacity(t *testing.T) {
	limiter := platformhttp.NewRateLimiter(2, time.Minute)
	handler := limiter.Middleware(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusOK)
	}))
	codes := []int{}
	for i := 0; i < 4; i++ {
		recorder := httptest.NewRecorder()
		handler.ServeHTTP(recorder, httptest.NewRequest("POST", "/api/v1/x", nil))
		codes = append(codes, recorder.Code)
	}
	if codes[0] != 200 || codes[1] != 200 {
		t.Fatalf("first requests within capacity throttled: %v", codes)
	}
	if codes[2] != 429 || codes[3] != 429 {
		t.Fatalf("over-capacity requests not throttled: %v", codes)
	}
}
