package server

import (
	"bytes"
	"html"
	"io/fs"
	"net/http"
)

// ogImage is how index.html names the image of the card a shared link shows.
const ogImage = `content="./og.png"`

// handleIndex serves the app's page with that image at a full address, which
// the Open Graph protocol asks for: link previews (iMessage, Slack, …) may
// skip a relative one and show a bare link instead.
func (s *Server) handleIndex(w http.ResponseWriter, r *http.Request) {
	page, err := fs.ReadFile(s.opts.Static, "index.html")
	if err != nil {
		http.NotFound(w, r)
		return
	}
	abs := `content="` + html.EscapeString(s.publicURL(r)) + `/og.png"`
	page = bytes.Replace(page, []byte(ogImage), []byte(abs), 1)
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.Header().Set("Cache-Control", "no-cache")
	w.Write(page)
}
