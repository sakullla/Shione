package engine

import (
	"testing"

	"github.com/tideecho/tideecho/internal/model"
)

func TestResponsesChallengeNeedsCompletedAssistantText(t *testing.T) {
	const body = `{"status":"completed","output":[{"role":"assistant","status":"completed","type":"message","content":[{"type":"output_text","text":"123abc"}]}]}`
	for _, tc := range []struct {
		body, nonce string
		want        bool
	}{
		{body, "123abc", true},
		{body, "wrong", false},
		{body, "", false},
		{`{"status":"completed"}`, "123abc", false},
	} {
		result := judgeService(ServiceOpenAI, FetchResult{StatusCode: 200, Body: tc.body}, tc.nonce)
		if (result.status == model.StatusSuccess) != tc.want {
			t.Fatalf("nonce=%q result=%+v wantSuccess=%v", tc.nonce, result, tc.want)
		}
	}
}
