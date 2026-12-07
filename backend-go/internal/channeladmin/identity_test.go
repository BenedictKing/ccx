package channeladmin

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/BenedictKing/ccx/internal/config"
	"github.com/gin-gonic/gin"
)

func TestExpectedChannelUID(t *testing.T) {
	gin.SetMode(gin.TestMode)
	for _, tc := range []struct {
		name    string
		query   string
		want    []string
		omitted bool
	}{
		{name: "omitted keeps index based behaviour", query: "", omitted: true},
		{name: "provided uid", query: "?expectedChannelUid=uid-a", want: []string{"uid-a"}},
		{name: "empty uid is still provided", query: "?expectedChannelUid=", want: []string{""}},
		{name: "undecodable uid is still provided", query: "?expectedChannelUid=%zz", want: []string{""}},
		{name: "other params are ignored", query: "?expectedChannelUid=uid-b&foo=bar", want: []string{"uid-b"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ctx, _ := gin.CreateTestContext(httptest.NewRecorder())
			ctx.Request = httptest.NewRequest(http.MethodPost, "/channels/0"+tc.query, nil)
			got := ExpectedChannelUID(ctx)
			if tc.omitted {
				if got != nil {
					t.Fatalf("ExpectedChannelUID() = %v, want nil", got)
				}
				return
			}
			if len(got) != len(tc.want) || got[0] != tc.want[0] {
				t.Fatalf("ExpectedChannelUID() = %v, want %v", got, tc.want)
			}
		})
	}
}

func TestRejectChannelUIDConflict(t *testing.T) {
	for _, tc := range []struct {
		name       string
		err        error
		wantReject bool
	}{
		{name: "wrapped conflict is rejected", err: fmt.Errorf("update: %w", config.ErrChannelUIDConflict), wantReject: true},
		{name: "other errors fall through", err: errors.New("无效的上游索引: 3")},
		{name: "nil error falls through", err: nil},
	} {
		t.Run(tc.name, func(t *testing.T) {
			response := httptest.NewRecorder()
			ctx, _ := gin.CreateTestContext(response)
			ctx.Request = httptest.NewRequest(http.MethodPut, "/channels/3", nil)
			if got := RejectChannelUIDConflict(ctx, tc.err); got != tc.wantReject {
				t.Fatalf("RejectChannelUIDConflict() = %v, want %v", got, tc.wantReject)
			}
			if !tc.wantReject {
				if response.Code != http.StatusOK || response.Body.Len() != 0 {
					t.Fatalf("non-conflict error wrote a response: %d %s", response.Code, response.Body)
				}
				return
			}
			var body map[string]string
			if err := json.Unmarshal(response.Body.Bytes(), &body); err != nil {
				t.Fatal(err)
			}
			if response.Code != http.StatusConflict || body["code"] != "CHANNEL_IDENTITY_CONFLICT" || body["error"] != config.ErrChannelUIDConflict.Error() {
				t.Fatalf("conflict response = %d %s", response.Code, response.Body)
			}
		})
	}
}
