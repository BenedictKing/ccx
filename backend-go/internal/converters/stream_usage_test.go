package converters

import (
	"reflect"
	"testing"

	"github.com/BenedictKing/ccx/internal/session"
	"github.com/BenedictKing/ccx/internal/types"
)

func TestResponsesToChatRequestsStreamUsage(t *testing.T) {
	for _, tc := range []struct {
		name    string
		stream  bool
		options interface{}
		want    interface{}
	}{
		{"stream", true, nil, map[string]interface{}{"include_usage": true}},
		{"stream keeps client options", true, map[string]interface{}{"include_obfuscation": false}, map[string]interface{}{"include_usage": true, "include_obfuscation": false}},
		{"non-stream", false, nil, nil},
	} {
		t.Run(tc.name, func(t *testing.T) {
			req := &types.ResponsesRequest{Model: "m", Input: "hi", Stream: tc.stream, StreamOptions: tc.options}
			converted, err := (&OpenAIChatConverter{}).ToProviderRequest(&session.Session{}, req)
			if err != nil {
				t.Fatal(err)
			}
			if got := converted.(map[string]interface{})["stream_options"]; !reflect.DeepEqual(got, tc.want) {
				t.Fatalf("stream_options = %#v, want %#v", got, tc.want)
			}
			if original, ok := tc.options.(map[string]interface{}); ok && len(original) != 1 {
				t.Fatalf("client stream_options mutated: %#v", original)
			}
		})
	}
}
