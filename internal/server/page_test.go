package server

import (
	"io"
	"net/http"
	"strings"
	"testing"
)

// The page names the link card's image by a full address, worked out from
// the request when no public URL is set.
func TestIndexCardImage(t *testing.T) {
	e := newEnv(t)
	req, _ := http.NewRequest("GET", e.srv.URL+"/", nil)
	req.Header.Set("X-Forwarded-Proto", "https")
	req.Host = "pay.example.com"
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	body, _ := io.ReadAll(resp.Body)
	if resp.StatusCode != 200 || !strings.HasPrefix(resp.Header.Get("Content-Type"), "text/html") {
		t.Fatalf("status %d, type %q", resp.StatusCode, resp.Header.Get("Content-Type"))
	}
	if want := `content="https://pay.example.com/og.png"`; !strings.Contains(string(body), want) {
		t.Fatalf("page lacks %s:\n%s", want, body)
	}
}
