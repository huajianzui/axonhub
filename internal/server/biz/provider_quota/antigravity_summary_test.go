package provider_quota

import (
	"fmt"
	"io"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/looplj/axonhub/internal/ent"
	"github.com/looplj/axonhub/internal/ent/channel"
	"github.com/looplj/axonhub/internal/objects"
	"github.com/looplj/axonhub/llm/httpclient"
)

// antigravitySummaryBody is the response captured from a live
// v1internal:retrieveUserQuotaSummary call. Both families publish the same two
// windows, which is what makes the grouping necessary.
const antigravitySummaryBody = `{
  "groups": [
    {
      "buckets": [
        {
          "bucketId": "gemini-weekly",
          "displayName": "Weekly Limit Remaining",
          "window": "weekly",
          "resetTime": "2026-09-30T07:50:22Z",
          "remainingFraction": 0.99997574
        },
        {
          "bucketId": "gemini-5h",
          "displayName": "Five Hour Limit Remaining",
          "window": "5h",
          "resetTime": "2026-09-24T10:33:24Z",
          "remainingFraction": 1
        }
      ],
      "displayName": "Gemini Models",
      "description": "Models within this group: Gemini Flash, Gemini Pro"
    },
    {
      "buckets": [
        {
          "bucketId": "3p-weekly",
          "displayName": "Weekly Limit Remaining",
          "window": "weekly",
          "resetTime": "2026-10-01T05:33:24Z",
          "remainingFraction": 0.5
        },
        {
          "bucketId": "3p-5h",
          "displayName": "Five Hour Limit Remaining",
          "window": "5h",
          "resetTime": "2026-09-24T10:33:24Z",
          "remainingFraction": 1
        }
      ],
      "displayName": "Claude and GPT models",
      "description": "Models within this group: Claude Opus, Claude Sonnet, GPT-OSS"
    }
  ]
}`

func parseSummaryForTest(t *testing.T, body string) QuotaData {
	t.Helper()

	summary, err := decodeAntigravityQuotaSummary([]byte(body))
	require.NoError(t, err)

	quota, err := parseAntigravityQuotaSummary(summary)
	require.NoError(t, err)

	return quota
}

// TestParseAntigravityQuotaSummary_KeepsBothFamilies is the regression guard for
// the reported defect: the model-list endpoint produced one row per model with no
// time windows. The summary endpoint must yield the four windows, and both
// families must survive normalization even though they share window names.
func TestParseAntigravityQuotaSummary_KeepsBothFamilies(t *testing.T) {
	quota := parseSummaryForTest(t, antigravitySummaryBody)

	require.Len(t, quota.Limits, 4, "both families publish a 5h and a weekly window")

	type key struct {
		group  string
		window string
	}

	got := make(map[key]float64, 4)
	for _, limit := range quota.Limits {
		require.Equal(t, QuotaLimitTypeToken, limit.Type)
		got[key{limit.Group, limit.Window}] = limit.UsageRatio
	}

	// Gemini is nearly untouched; Claude/GPT has burned half its weekly window.
	require.InDelta(t, 1-0.99997574, got[key{"Gemini", QuotaWindow7d}], 1e-6)
	require.InDelta(t, 0, got[key{"Gemini", QuotaWindow5h}], 1e-9)
	require.InDelta(t, 0.5, got[key{"Claude/GPT", QuotaWindow7d}], 1e-9)
	require.InDelta(t, 0, got[key{"Claude/GPT", QuotaWindow5h}], 1e-9)
}

// Gemini 4 Argon is a third pool with its own weekly window. It must not be
// folded into the Gemini weekly window, and Claude 5.5 draws from the shared
// Claude/GPT pool, which stays visible beside it.
func TestParseAntigravityQuotaSummary_KeepsArgonSeparate(t *testing.T) {
	body := `{
	  "groups": [
	    {"displayName":"Gemini Models","buckets":[
	      {"bucketId":"gemini-weekly","window":"weekly","remainingFraction":1,"resetTime":"2026-10-27T03:16:46Z"},
	      {"bucketId":"gemini-5h","window":"5h","remainingFraction":1,"resetTime":"2026-10-20T08:16:46Z"}
	    ]},
	    {"displayName":"Claude and GPT models","buckets":[
	      {"bucketId":"3p-weekly","window":"weekly","remainingFraction":0.9997464,"resetTime":"2026-10-27T03:36:12Z"},
	      {"bucketId":"3p-5h","window":"5h","remainingFraction":0.9994928,"resetTime":"2026-10-20T08:36:12Z"}
	    ]},
	    {"displayName":"Gemini 4 Argon","buckets":[
	      {"bucketId":"gemini-argon-wtu-weekly","displayName":"Gemini 4 Argon Weekly Limit","window":"weekly","remainingFraction":0.89908546,"resetTime":"2026-10-26T08:08:03Z"}
	    ]}
	  ]
	}`

	quota := parseSummaryForTest(t, body)

	require.Len(t, quota.Limits, 5)

	type key struct {
		group  string
		window string
	}

	got := make(map[key]float64, 5)
	for _, limit := range quota.Limits {
		got[key{limit.Group, limit.Window}] = limit.UsageRatio
	}

	require.InDelta(t, 0, got[key{"Gemini", QuotaWindow7d}], 1e-9)
	require.InDelta(t, 1-0.89908546, got[key{"Gemini 4 Argon", QuotaWindow7d}], 1e-6)
	require.InDelta(t, 1-0.9994928, got[key{"Claude/GPT", QuotaWindow5h}], 1e-6)
	require.Equal(t, []string{"Gemini", "Gemini", "Gemini 4 Argon", "Claude/GPT", "Claude/GPT"}, []string{
		quota.Limits[0].Group,
		quota.Limits[1].Group,
		quota.Limits[2].Group,
		quota.Limits[3].Group,
		quota.Limits[4].Group,
	})
}

func TestParseAntigravityQuotaSummary_WindowsAreNormalized(t *testing.T) {
	quota := parseSummaryForTest(t, antigravitySummaryBody)

	windows := make([]string, 0, len(quota.Limits))
	for _, limit := range quota.Limits {
		windows = append(windows, limit.Window)
	}

	// The console only labels the normalized identifiers, so "weekly" must not
	// reach the limit as-is.
	require.Contains(t, windows, QuotaWindow7d)
	require.Contains(t, windows, QuotaWindow5h)
	require.NotContains(t, windows, "weekly")
}

// The headline status has to follow the tightest window; a nearly full Gemini
// window must not mask an exhausted Claude/GPT one.
func TestParseAntigravityQuotaSummary_StatusFollowsWorstWindow(t *testing.T) {
	body := `{"groups":[{"displayName":"Gemini Models","buckets":[
	  {"bucketId":"gemini-5h","window":"5h","remainingFraction":1}]},
	  {"displayName":"Claude and GPT models","buckets":[
	  {"bucketId":"3p-5h","window":"5h","remainingFraction":0}]}]}`

	quota := parseSummaryForTest(t, body)

	require.Equal(t, "exhausted", quota.Status)
	require.False(t, quota.Ready)
}

func TestParseAntigravityQuotaSummary_ResetTimeIsParsed(t *testing.T) {
	resetAt := time.Now().UTC().Add(7 * 24 * time.Hour).Truncate(time.Second)
	body := fmt.Sprintf(`{"groups":[{"displayName":"Gemini Models","buckets":[
	  {"bucketId":"gemini-5h","window":"5h","remainingFraction":1,"resetTime":"%s"}]}]}`,
		resetAt.Format(time.RFC3339))

	quota := parseSummaryForTest(t, body)

	require.NotNil(t, quota.NextResetAt)
	require.True(t, quota.NextResetAt.Equal(resetAt))
}

func TestParseAntigravityQuotaSummary_RejectsEmptySummary(t *testing.T) {
	_, err := decodeAntigravityQuotaSummary([]byte(`{"groups":[]}`))
	require.Error(t, err)

	// A group with no usable bucket cannot produce limits.
	_, err = parseAntigravityQuotaSummary(&antigravityQuotaSummary{
		Groups: []antigravityQuotaGroup{{DisplayName: "Gemini Models"}},
	})
	require.Error(t, err)
}

func TestAntigravityQuotaWindow(t *testing.T) {
	for _, tc := range []struct {
		window   string
		bucketID string
		want     string
	}{
		{"weekly", "gemini-weekly", QuotaWindow7d},
		{"5h", "gemini-5h", QuotaWindow5h},
		{"", "unknown-bucket", "unknown-bucket"},
		{"6h", "x", "6h"},
	} {
		t.Run(tc.window, func(t *testing.T) {
			require.Equal(t, tc.want, antigravityQuotaWindow(tc.window, tc.bucketID))
		})
	}
}

// antigravityRefusalBody is the payload Google returns when the account has not
// been verified. The summary endpoint is the only source of window data, so this
// refusal is what makes the console fall back to per-model rows; the reason has
// to reach the log or the change looks like a regression in AxonHub.
const antigravityRefusalBody = `{
  "error": {
    "code": 403,
    "message": "Verify your account to continue.",
    "status": "PERMISSION_DENIED",
    "details": [
      {
        "@type": "type.googleapis.com/google.rpc.ErrorInfo",
        "reason": "VALIDATION_REQUIRED",
        "domain": "cloudcode-pa.googleapis.com",
        "metadata": {
          "validation_error_message": "Verify your account to continue.",
          "validation_url": "https://accounts.google.com/signin/continue"
        }
      }
    ]
  }
}`

func TestAntigravitySummaryReason_NamesTheUpstreamRefusal(t *testing.T) {
	reason := antigravitySummaryReason([]byte(antigravityRefusalBody))

	require.Contains(t, reason, "VALIDATION_REQUIRED", "the machine-readable reason must survive")
	require.Contains(t, reason, "Verify your account", "the human-readable message must survive")
}

func TestAntigravitySummaryReason_FallsBackToTheBody(t *testing.T) {
	require.Equal(t, "plain text failure", antigravitySummaryReason([]byte("plain text failure")))
}

// A refused summary is reported rather than swallowed by a fallback, so the
// console can say the quota is unavailable instead of showing a different
// quantity. The reason has to survive, because it is the difference between
// "AxonHub broke" and "the account needs verifying".
func TestAntigravityChecker_ReportsWhyTheSummaryFailed(t *testing.T) {
	httpClient := httpclient.NewHttpClientWithClient(&http.Client{Transport: roundTripFunc(func(r *http.Request) (*http.Response, error) {
		return &http.Response{
			StatusCode: http.StatusForbidden,
			Status:     "403 Forbidden",
			Header:     make(http.Header),
			Body:       io.NopCloser(strings.NewReader(antigravityRefusalBody)),
		}, nil
	})})

	checker := NewAntigravityQuotaChecker(httpClient)

	_, err := checker.CheckQuota(t.Context(), &ent.Channel{
		Name: "Antigravity",
		Type: channel.TypeAntigravity,
		Credentials: objects.ChannelCredentials{
			APIKey: "refresh-token|project-id",
			OAuth: &objects.OAuthCredentials{
				AccessToken: "access-token",
				ExpiresAt:   time.Now().Add(time.Hour),
			},
		},
	})

	require.Error(t, err)
	require.Contains(t, err.Error(), "VALIDATION_REQUIRED")
	require.Contains(t, err.Error(), "Verify your account")
}

// A provider that does not report groups must keep merging duplicate windows, so
// adding the group to the identity cannot regress the other channels.
func TestNormalizeQuotaLimits_MergesWindowsWithoutGroups(t *testing.T) {
	limits := []QuotaLimitStatus{
		{
			Type: QuotaLimitTypeToken, Window: QuotaWindow5h,
			Status: "available", UsageRatio: 0.2,
		},
		{
			Type: QuotaLimitTypeToken, Window: QuotaWindow5h,
			Status: "exhausted", UsageRatio: 1,
		},
	}

	normalized := normalizeQuotaLimits(limits, time.Now())
	require.Len(t, normalized, 1, "ungrouped duplicates still merge")
	require.Equal(t, "exhausted", normalized[0].Status)
}

func TestNormalizeQuotaLimits_KeepsGroupsApart(t *testing.T) {
	limits := []QuotaLimitStatus{
		{
			Type: QuotaLimitTypeToken, Window: QuotaWindow5h, Group: "Gemini",
			Status: "available", UsageRatio: 0.2,
		},
		{
			Type: QuotaLimitTypeToken, Window: QuotaWindow5h, Group: "Claude/GPT",
			Status: "exhausted", UsageRatio: 1,
		},
	}

	normalized := normalizeQuotaLimits(limits, time.Now())
	require.Len(t, normalized, 2, "different groups are different limits")
}
