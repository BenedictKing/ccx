package channeladmin

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/BenedictKing/ccx/internal/config"
	"github.com/gin-gonic/gin"
)

func performRequest(handler gin.HandlerFunc, id, body string) *httptest.ResponseRecorder {
	response := httptest.NewRecorder()
	ctx, _ := gin.CreateTestContext(response)
	ctx.Request = httptest.NewRequest(http.MethodPost, "/channels/"+id, strings.NewReader(body))
	ctx.Request.Header.Set("Content-Type", "application/json")
	ctx.Params = gin.Params{{Key: "id", Value: id}}
	handler(ctx)
	return response
}

func decodeResponse(t *testing.T, response *httptest.ResponseRecorder) map[string]any {
	t.Helper()

	var body map[string]any
	if err := json.Unmarshal(response.Body.Bytes(), &body); err != nil {
		t.Fatalf("decode response: %v", err)
	}
	return body
}

func TestNamedChannelStatusHandler(t *testing.T) {
	tests := []struct {
		name          string
		id            string
		body          string
		setError      error
		wantStatus    int
		wantError     string
		wantCalled    bool
		wantChannelID int
		wantState     string
	}{
		{
			name:       "invalid channel id",
			id:         "bad",
			body:       `{"status":"active"}`,
			wantStatus: http.StatusBadRequest,
			wantError:  "Invalid channel ID",
		},
		{
			name:       "invalid request body",
			id:         "12",
			body:       `{`,
			wantStatus: http.StatusBadRequest,
			wantError:  "Invalid request body",
		},
		{
			name:       "unknown channel",
			id:         "12",
			body:       `{"status":"active"}`,
			setError:   errors.New("无效的上游索引"),
			wantStatus: http.StatusNotFound,
			wantError:  "Channel not found",
			wantCalled: true,
		},
		{
			name:       "channel identity conflict",
			id:         "12",
			body:       `{"status":"active"}`,
			setError:   fmt.Errorf("wrap: %w", config.ErrChannelUIDConflict),
			wantStatus: http.StatusConflict,
			wantError:  config.ErrChannelUIDConflict.Error(),
			wantCalled: true,
		},
		{
			name:       "configuration error",
			id:         "12",
			body:       `{"status":"active"}`,
			setError:   errors.New("write failed"),
			wantStatus: http.StatusBadRequest,
			wantError:  "write failed",
			wantCalled: true,
		},
		{
			name:          "updates channel status",
			id:            "12",
			body:          `{"status":"suspended"}`,
			wantStatus:    http.StatusOK,
			wantCalled:    true,
			wantChannelID: 12,
			wantState:     "suspended",
		},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			called := false
			channelID := 0
			status := ""
			handler := NamedChannelStatusHandler(func(id int, nextStatus string, expectedUID ...string) error {
				called = true
				channelID = id
				status = nextStatus
				return test.setError
			}, "Channel status updated")

			response := performRequest(handler, test.id, test.body)
			if response.Code != test.wantStatus {
				t.Fatalf("status = %d, want %d", response.Code, test.wantStatus)
			}
			if called != test.wantCalled {
				t.Fatalf("setter called = %t, want %t", called, test.wantCalled)
			}
			if test.wantError != "" {
				body := decodeResponse(t, response)
				if got := body["error"]; got != test.wantError {
					t.Fatalf("error = %v, want %q", got, test.wantError)
				}
				if test.wantStatus == http.StatusConflict && body["code"] != ConflictCode {
					t.Fatalf("conflict code = %v, want %q", body["code"], ConflictCode)
				}
				return
			}
			if channelID != test.wantChannelID || status != test.wantState {
				t.Fatalf("setter received (%d, %q), want (%d, %q)", channelID, status, test.wantChannelID, test.wantState)
			}
			body := decodeResponse(t, response)
			if body["success"] != true || body["message"] != "Channel status updated" || body["status"] != test.wantState {
				t.Fatalf("unexpected success response: %#v", body)
			}
		})
	}
}

func TestNamedChannelPromotionHandler(t *testing.T) {
	tests := []struct {
		name             string
		id               string
		body             string
		setError         error
		wantStatus       int
		wantError        string
		wantCalled       bool
		wantChannelID    int
		wantDurationSecs int
		wantMessage      string
	}{
		{
			name:       "invalid channel id",
			id:         "bad",
			body:       `{"duration":60}`,
			wantStatus: http.StatusBadRequest,
			wantError:  "Invalid channel ID",
		},
		{
			name:       "invalid request body",
			id:         "12",
			body:       `{`,
			wantStatus: http.StatusBadRequest,
			wantError:  "Invalid request body",
		},
		{
			name:       "channel identity conflict",
			id:         "12",
			body:       `{"duration":60}`,
			setError:   fmt.Errorf("wrap: %w", config.ErrChannelUIDConflict),
			wantStatus: http.StatusConflict,
			wantError:  config.ErrChannelUIDConflict.Error(),
			wantCalled: true,
		},
		{
			name:       "configuration error",
			id:         "12",
			body:       `{"duration":60}`,
			setError:   errors.New("write failed"),
			wantStatus: http.StatusBadRequest,
			wantError:  "write failed",
			wantCalled: true,
		},
		{
			name:          "clears promotion",
			id:            "12",
			body:          `{"duration":0}`,
			wantStatus:    http.StatusOK,
			wantCalled:    true,
			wantChannelID: 12,
			wantMessage:   "Promotion cleared",
		},
		{
			name:             "sets promotion duration",
			id:               "12",
			body:             `{"duration":60}`,
			wantStatus:       http.StatusOK,
			wantCalled:       true,
			wantChannelID:    12,
			wantDurationSecs: 60,
			wantMessage:      "Promotion set",
		},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			called := false
			channelID := 0
			duration := time.Duration(0)
			handler := NamedChannelPromotionHandler(func(id int, nextDuration time.Duration, expectedUID ...string) error {
				called = true
				channelID = id
				duration = nextDuration
				return test.setError
			}, "Invalid channel ID", "Invalid request body", "Promotion cleared", "Promotion set")

			response := performRequest(handler, test.id, test.body)
			if response.Code != test.wantStatus {
				t.Fatalf("status = %d, want %d", response.Code, test.wantStatus)
			}
			if called != test.wantCalled {
				t.Fatalf("setter called = %t, want %t", called, test.wantCalled)
			}
			if test.wantError != "" {
				body := decodeResponse(t, response)
				if got := body["error"]; got != test.wantError {
					t.Fatalf("error = %v, want %q", got, test.wantError)
				}
				if test.wantStatus == http.StatusConflict && body["code"] != ConflictCode {
					t.Fatalf("conflict code = %v, want %q", body["code"], ConflictCode)
				}
				return
			}
			if channelID != test.wantChannelID || duration != time.Duration(test.wantDurationSecs)*time.Second {
				t.Fatalf("setter received (%d, %s), want (%d, %ds)", channelID, duration, test.wantChannelID, test.wantDurationSecs)
			}
			body := decodeResponse(t, response)
			if body["success"] != true || body["message"] != test.wantMessage {
				t.Fatalf("unexpected success response: %#v", body)
			}
			if test.wantDurationSecs > 0 && body["duration"] != float64(test.wantDurationSecs) {
				t.Fatalf("duration = %v, want %d", body["duration"], test.wantDurationSecs)
			}
		})
	}
}
