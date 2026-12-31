//go:build !(android || ios)

package gui

import (
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/alexballas/refyne/v2"

	"go2tv.app/go2tv/v3/devices"
	"go2tv.app/go2tv/v3/internal/mediasource"
)

// A TV that refuses to pause a converted stream gets it stopped, and Play goes
// on from the same position.
func TestRefusedDLNAPauseHoldsCast(t *testing.T) {
	for _, stop := range []bool{false, true} {
		s, playing, _, _, _ := newSeekRestartTest(t, nil)
		actions := make(chan string, 64)
		refusing := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			_, action, _ := strings.Cut(strings.Trim(r.Header.Get("SOAPAction"), `"`), "#")
			actions <- action
			if action == "Pause" {
				w.WriteHeader(http.StatusInternalServerError)
				_, _ = w.Write([]byte("<UPnPError><errorCode>701</errorCode></UPnPError>"))
				return
			}
			playing.Config.Handler.ServeHTTP(w, r)
		}))
		t.Cleanup(refusing.Close)
		s.tvdata.ControlURL, s.tvdata.EventURL, s.tvdata.MediaType = refusing.URL, refusing.URL, "video/mp4"
		device := devType{addr: refusing.URL, deviceType: devices.DeviceTypeDLNA}
		s.setActiveDevice(device)
		s.selectedDevice = device
		s.controlURL, s.eventURL = refusing.URL, refusing.URL
		_ = s.CurrentPos.Set("00:00:42")
		old := s.tvdata

		playAction(s)
		awaitAction(t, actions, "Stop")
		waitUI(t, 5*time.Second, func() bool { return s.heldCast.Load() != nil })
		if stop {
			fyne.DoAndWait(func() { stopAction(s) })
			if s.heldCast.Load() != nil {
				t.Fatal("Stop kept the position")
			}
			continue
		}
		playAction(s)
		awaitRestart(t, s, old)
		awaitAction(t, actions, "SetAVTransportURI")
		if s.tvdata.FFmpegSeek != 42 {
			t.Fatalf("went on from %d s, want 42", s.tvdata.FFmpegSeek)
		}
	}
}

type arrivingMedia struct {
	mediasource.Source
	url      string
	complete bool
}

func (m *arrivingMedia) URL() string    { return m.url }
func (m *arrivingMedia) Complete() bool { return m.complete }

func TestTorrentSubtitlesNeedWholeDownload(t *testing.T) {
	ffmpeg, err := exec.LookPath("ffmpeg")
	if err != nil {
		t.Skip("ffmpeg required")
	}
	s, _, _ := newSeekMediaTestScreen(t)
	s.ffmpegPath = ffmpeg
	dir := t.TempDir()
	cmd := exec.CommandContext(t.Context(), ffmpeg, "-v", "error", "-f", "srt", "-i", "pipe:0", "-c:s", "srt", filepath.Join(dir, "film.mkv"))
	cmd.Stdin = strings.NewReader("1\n00:00:15,000 --> 00:00:16,000\nline\n")
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Skipf("cannot make the sample: %v: %s", err, out)
	}
	files := httptest.NewServer(http.FileServer(http.Dir(dir)))
	t.Cleanup(files.Close)
	media := &arrivingMedia{url: files.URL + "/film.mkv"}
	path := filepath.Join("torrent", "film.mkv")
	t.Cleanup(mediasource.Register(path, media))
	s.mediafile, s.subsfile = path, ""
	t.Cleanup(func() {
		for _, file := range s.tempFiles {
			_ = os.Remove(file)
		}
	})

	prepareTorrentSubtitles(t.Context(), s, path, true)
	if s.subsfile != "" {
		t.Fatal("read a file that is still downloading")
	}
	media.complete = true
	prepareTorrentSubtitles(t.Context(), s, path, true)
	extracted := s.subsfile
	if body, _ := os.ReadFile(extracted); !strings.Contains(string(body), "line") {
		t.Fatalf("subtitles %q", body)
	}
	prepareTorrentSubtitles(t.Context(), s, path, true)
	if s.subsfile != extracted {
		t.Fatal("extracted again")
	}
	prepareTorrentSubtitles(t.Context(), s, path, false)
	if s.subsfile != "" {
		t.Fatal("kept for a cast that burns them")
	}
}
