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
	s.download = func(ctx context.Context, raw string) (Subscription, error) {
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

func TestOriginalSubscriptionUserInfo(t *testing.T) {
	const initial = "upload=32; download=512; total=1024; expire=1987654321"
	const updated = "upload=32; download=768; total=1024; expire=1987654321"
	responses := make(chan Subscription, 4)
	responses <- Subscription{Body: []byte(testYAML), UserInfo: initial}
	responses <- Subscription{Body: []byte("proxies: []"), UserInfo: updated}
	responses <- Subscription{Body: []byte(testYAML), UserInfo: updated}
	responses <- Subscription{Body: []byte(testYAML)}
	close(responses)
	ts := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		response, ok := <-responses
		if !ok {
			t.Error("unexpected upstream request")
			w.WriteHeader(http.StatusServiceUnavailable)
			return
		}
		if response.UserInfo != "" {
			w.Header().Set("subscription-userinfo", response.UserInfo)
		}
		w.Write(response.Body)
	}))
	defer ts.Close()
	dir := t.TempDir()
	open := func() *Service {
		s, err := New(dir)
		if err != nil {
			t.Fatal(err)
		}
		s.download = func(ctx context.Context, raw string) (Subscription, error) {
			return fetchWithClient(ctx, raw, ts.Client())
		}
		return s
	}
	s := open()
	if err := s.SaveSource(t.Context(), "", SourceInput{Name: "remote", Content: ts.URL, Enabled: true}); err != nil {
		t.Fatal(err)
	}
	src := s.View().Sources[0].ID
	device := DeviceInfo{Name: "phone", Sources: []string{src}, Original: true}
	id, err := s.SaveDevice(device)
	if err != nil {
		t.Fatal(err)
	}
	path, err := s.Link(id, false)
	if err != nil {
		t.Fatal(err)
	}
	check := func(want string) {
		t.Helper()
		sub, err := s.Download(strings.TrimPrefix(path, "/sub/"))
		if err != nil || sub.UserInfo != want || string(sub.Body) != testYAML {
			t.Fatalf("wrong subscription snapshot: got userinfo %q, want %q, err %v", sub.UserInfo, want, err)
		}
	}
	s = open()
	check(initial)
	for _, provider := range []bool{false, true} {
		sub, err := (DeviceInfo{Sources: device.Sources, Provider: provider}).render(s.data.Sources)
		if err != nil || sub.UserInfo != "" {
			t.Fatal("generated profiles must not include the upstream quota", err)
		}
	}
	if err = s.Refresh(t.Context(), src); err == nil {
		t.Fatal("accepted invalid subscription")
	}
	check(initial)
	for _, want := range []string{updated, ""} {
		if err = s.Refresh(t.Context(), src); err != nil {
			t.Fatal(err)
		}
		check(want)
	}
}
