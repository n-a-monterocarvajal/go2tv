package httphandlers

import (
	"context"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"testing"

	"go2tv.app/go2tv/v3/soapcalls"
	"go2tv.app/go2tv/v3/utils"
)

// A copied video cannot carry burned-in text, so the renderer gets a file in
// step with where the stream starts.
func TestCopiedVideoServesSubtitles(t *testing.T) {
	address, err := utils.URLtoListenIPandPort("http://127.0.0.1:1400")
	if err != nil {
		t.Fatal(err)
	}
	subs := filepath.Join(t.TempDir(), "movie.srt")
	if err := os.WriteFile(subs, []byte("1\n00:00:15,000 --> 00:00:16,000\ntext\n\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	base := "http://" + address
	tv := &soapcalls.TVPayload{
		MediaURL: base + "/movie.mkv", SubtitlesURL: base + "/movie.srt", CallbackURL: base + "/callback",
		MediaType: "video/x-matroska", Transcode: true, FFmpegSubsPath: subs,
		Conversion: utils.Conversion{CopyVideo: true, Start: 12.5},
	}
	tv.SetContext(context.Background())
	server, started := NewServer(address), make(chan error)
	go server.StartServer(started, "movie.mkv", subs, tv, nil)
	if err := <-started; err != nil {
		t.Fatal(err)
	}
	defer server.StopServer()
	res, err := http.Get(tv.SubtitlesURL)
	if err != nil {
		t.Fatal(err)
	}
	defer res.Body.Close()
	body, _ := io.ReadAll(res.Body)
	if want := "1\n00:00:02,500 --> 00:00:03,500\ntext\n\n"; string(body) != want {
		t.Fatalf("got %q, want %q", body, want)
	}
}
