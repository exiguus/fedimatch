package api_test

import (
	"encoding/json"
	"testing"

	"github.com/exiguus/fedimatch/internal/api"
)

const testTimestamp = "2026-12-28T12:00:00Z"

func TestStatusResponseJSON(t *testing.T) {
	t.Parallel()
	resp := api.StatusResponse{
		Status:    "ok",
		Service:   "fedimatch",
		Timestamp: testTimestamp,
	}
	data, err := json.Marshal(resp)
	if err != nil {
		t.Fatalf("marshal StatusResponse: %v", err)
	}

	// The exact key names matter: the CI e2e checks grep for them.
	want := `{"status":"ok","service":"fedimatch","timestamp":"` + testTimestamp + `"}`
	if string(data) != want {
		t.Errorf("StatusResponse JSON = %s, want %s", data, want)
	}

	var decoded api.StatusResponse
	if uerr := json.Unmarshal(data, &decoded); uerr != nil {
		t.Fatalf("unmarshal StatusResponse: %v", uerr)
	}
	if decoded != resp {
		t.Errorf("round trip = %+v, want %+v", decoded, resp)
	}
}

func TestErrorResponseJSON(t *testing.T) {
	t.Parallel()
	const statusBadRequest = 400
	resp := api.ErrorResponse{
		Status:    statusBadRequest,
		Error:     "bad request",
		Timestamp: testTimestamp,
	}
	data, err := json.Marshal(resp)
	if err != nil {
		t.Fatalf("marshal ErrorResponse: %v", err)
	}

	want := `{"status":400,"error":"bad request","timestamp":"` + testTimestamp + `"}`
	if string(data) != want {
		t.Errorf("ErrorResponse JSON = %s, want %s", data, want)
	}

	var decoded api.ErrorResponse
	if uerr := json.Unmarshal(data, &decoded); uerr != nil {
		t.Fatalf("unmarshal ErrorResponse: %v", uerr)
	}
	if decoded != resp {
		t.Errorf("round trip = %+v, want %+v", decoded, resp)
	}
}
