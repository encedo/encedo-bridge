package version

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestLatest(t *testing.T) {
	for location, want := range map[string]string{
		"/encedo/encedo-bridge/releases/tag/v0.12.3":      "0.12.3",
		"/encedo/encedo-bridge/releases":                  "", // none published
		"/encedo/encedo-bridge/releases/tag/v1.0.0-rc1":   "",
		"/encedo/encedo-bridge/releases/tag/v1.0.$(calc)": "",
		"": "",
	} {
		s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.Method != http.MethodHead || r.URL.Path != "/releases/latest" {
				t.Errorf("asked for %s %s", r.Method, r.URL.Path)
			}
			if location != "" {
				w.Header().Set("Location", location)
				w.WriteHeader(http.StatusFound)
			}
		}))
		got, err := latest(context.Background(), s.URL)
		s.Close()
		if got != want || (err == nil) != (want != "") {
			t.Errorf("%q: %q, %v; want %q", location, got, err, want)
		}
	}
}

func TestNewer(t *testing.T) {
	for _, c := range []struct {
		a, b string
		want bool
	}{{"0.11.0", "0.10.0", true}, {"0.10.0", "0.9.0", true}, {"1.0.0", "0.99.9", true}, {"0.10.1", "0.10.0", true}, {"0.10.0", "0.10.0", false}, {"0.9.9", "0.10.0", false}} {
		if got := newer(c.a, c.b); got != c.want {
			t.Errorf("%s newer than %s: %v", c.a, c.b, got)
		}
	}
}
