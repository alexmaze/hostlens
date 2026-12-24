package subhub

import (
	"bytes"
	"context"
	"log"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestSubscriptionHTTPDiagnostics(t *testing.T) {
	var logs bytes.Buffer
	prior := log.Writer()
	log.SetOutput(&logs)
	defer log.SetOutput(prior)
	const private = "private-test-value"
	ts := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.UserAgent() != "clash.meta/v1.19.35" {
			t.Errorf("unexpected subscription User-Agent: %q", r.UserAgent())
		}
		switch r.URL.Path {
		case "/go":
			http.Redirect(w, r, "/challenge?key="+private, 302)
			return
		case "/challenge":
			w.Header().Set("Cf-Mitigated", "challenge")
		case "/auth":
			w.Header().Set("WWW-Authenticate", "Bearer "+private)
		case "/valid":
			w.Write([]byte(testYAML))
			return
		}
		http.Error(w, private, http.StatusForbidden)
	}))
	defer ts.Close()
	s, err := New(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	s.download = func(ctx context.Context, raw string) (string, error) {
		return fetchWithClient(ctx, raw, ts.Client())
	}
	for _, tc := range []struct{ path, hint, reason string }{
		{"/go", "网页验证", "reason=challenge redirected=true"},
		{"/auth", "额外认证", "reason=authentication redirected=false"},
		{"/denied", "拒绝", "reason=forbidden redirected=false"},
	} {
		logs.Reset()
		err = s.SaveSource(t.Context(), "", SourceInput{Name: private, Enabled: true, Content: ts.URL + tc.path + "?key=" + private})
		if err == nil || !strings.Contains(err.Error(), "HTTP 403") || !strings.Contains(err.Error(), tc.hint) || len(s.View().Sources) != 0 {
			t.Fatalf("failure: %v", err)
		}
		if !strings.Contains(logs.String(), "status=403 "+tc.reason) || !strings.Contains(logs.String(), "stage=fetch result=failed") {
			t.Error("missing diagnostics")
		}
		for _, v := range []string{private, ts.URL} {
			if strings.Contains(logs.String()+err.Error(), v) {
				t.Fatal("sensitive data in error or log")
			}
		}
	}
	if err := s.SaveSource(t.Context(), "", SourceInput{Name: private, Enabled: true, Content: ts.URL + "/valid?key=" + private}); err != nil || s.View().Count != 2 {
		t.Fatal("valid subscription import failed", err)
	}
}
