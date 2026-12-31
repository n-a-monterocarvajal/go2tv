//go:build !(android || ios)

package gui

import (
	"io"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/alexballas/refyne/v2"
	"github.com/alexballas/refyne/v2/test"
	"github.com/alexballas/refyne/v2/widget"

	"go2tv.app/go2tv/v3/devices"
	"go2tv.app/go2tv/v3/utils"
)

func TestDLNAConversionPanel(t *testing.T) {
	test.NewTempApp(t)
	prefs := fyne.CurrentApp().Preferences()
	panel := newDLNAConversionPanel().(*fyne.Container)
	columns, note := panel.Objects[0].(*fyne.Container), panel.Objects[1]
	field := func(i int) *widget.Select {
		return columns.Objects[i].(*fyne.Container).Objects[1].(*widget.Select)
	}
	convert, audio := field(0), field(1)
	if convert.SelectedIndex() != 0 || note.Visible() || audio.SelectedIndex() != 0 {
		t.Fatal("defaults must keep converting video and audio to stereo")
	}
	panel.Resize(fyne.NewSize(700, 200))
	convert.SetSelectedIndex(1)
	audio.SetSelectedIndex(1)
	if prefs.String(dlnaConvertPref) != dlnaConvertAudio || !prefs.Bool(dlnaSurroundPref) || !note.Visible() {
		t.Fatal("audio only not stored, or its subtitle note hidden")
	}
	if note.Position().Y < columns.Size().Height {
		t.Fatal("note shown over the choices")
	}
	convert.SetSelectedIndex(2)
	if prefs.String(dlnaConvertPref) != dlnaConvertVideo || note.Visible() || !audio.Disabled() {
		t.Fatal("video only: no note, no audio format")
	}
}

func TestDLNAConversionPanelVisibility(t *testing.T) {
	test.NewTempApp(t)
	tt := []struct {
		name                  string
		device                string
		transcode, screencast bool
		want                  bool
	}{
		{"Transcode off", devices.DeviceTypeDLNA, false, false, false},
		{"DLNA", devices.DeviceTypeDLNA, true, false, true},
		{"no device yet", "", true, false, true},
		{"Chromecast", devices.DeviceTypeChromecast, true, false, false},
		{"AirPlay", devices.DeviceTypeAirPlay, true, false, false},
		{"Cast Desktop", devices.DeviceTypeDLNA, true, true, false},
	}
	for _, tc := range tt {
		t.Run(tc.name, func(t *testing.T) {
			s := &FyneScreen{Transcode: tc.transcode, Screencast: tc.screencast, selectedDeviceType: tc.device, dlnaConversionPanel: newDLNAConversionPanel()}
			s.refreshDLNAConversionPanel()
			if got := s.dlnaConversionPanel.Visible(); got != tc.want {
				t.Fatalf("visible %v, want %v", got, tc.want)
			}
		})
	}
}

func TestExtractedSubtitleReused(t *testing.T) {
	file := filepath.Join(t.TempDir(), "subs.srt")
	extracted := extractedSubtitle{"movie.mkv", []int{1}, file}
	if extracted.path("movie.mkv", []int{1}) != "" {
		t.Fatal("deleted file reused")
	}
	if err := os.WriteFile(file, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	if extracted.path("movie.mkv", []int{1}) != file || extracted.path("movie.mkv", []int{2}) != "" || extracted.path("other.mkv", []int{1}) != "" {
		t.Fatal("extraction must be reused for the same track only")
	}
}

// Casts and seeks a DTS movie with only its audio converted.
func TestDLNACastCopiesVideo(t *testing.T) {
	ffmpeg, err := exec.LookPath("ffmpeg")
	if err != nil {
		t.Skip("ffmpeg required")
	}
	s, _, _ := newSeekMediaTestScreen(t)
	s.ffmpegPath = ffmpeg
	movie := filepath.Join(t.TempDir(), "film.mkv")
	cmd := exec.CommandContext(t.Context(), ffmpeg, "-v", "error", "-f", "lavfi", "-i", "testsrc2=s=320x180:r=25:d=20",
		"-f", "lavfi", "-i", "sine=d=20", "-f", "srt", "-i", "pipe:0", "-map", "0", "-map", "1", "-map", "2",
		"-c:v", "libx264", "-g", "100", "-sc_threshold", "0", "-c:a", "dca", "-strict", "-2", "-ac", "6", "-c:s", "srt", movie)
	cmd.Stdin = strings.NewReader("1\n00:00:15,000 --> 00:00:16,000\nline\n")
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Skipf("cannot make the sample: %v: %s", err, out)
	}
	prefs := fyne.CurrentApp().Preferences()
	prefs.SetString(dlnaConvertPref, dlnaConvertAudio)
	prefs.SetBool(dlnaSurroundPref, true)
	if err := selectTestMedia(s, movie); err != nil {
		t.Fatal(err)
	}
	s.subsfile = ""
	fyne.DoAndWait(func() {
		s.SelectInternalSubs.Options = []string{"eng"}
		s.SelectInternalSubs.SetSelected("eng")
	})
	t.Cleanup(func() {
		for _, path := range s.tempFiles {
			_ = os.Remove(path)
		}
	})

	renderer, actions := dlnaTestRenderer(t, "PLAYING")
	t.Cleanup(func() { stopActionSync(s) })
	device := devType{addr: renderer.URL, deviceType: devices.DeviceTypeDLNA}
	s.selectedDevice, s.selectedDeviceType = device, device.deviceType
	s.controlURL, s.eventURL, s.pinnedIP = renderer.URL, renderer.URL, "127.0.0.1"
	awaitCast := func() {
		t.Helper()
		deadline := time.After(10 * time.Second)
		for {
			select {
			case action := <-actions:
				if action == "SetAVTransportURI" {
					return
				}
			case <-deadline:
				t.Fatal("not cast")
			}
		}
	}
	check := func(seek int, cue string) {
		t.Helper()
		tv := s.tvdata
		if !tv.Conversion.CopyVideo || !tv.Conversion.Surround || tv.FFmpegSeek != seek {
			t.Fatalf("conversion %+v from %d s, want a copy from %d s", tv.Conversion, tv.FFmpegSeek, seek)
		}
		res, err := http.Get(tv.SubtitlesURL)
		if err != nil {
			t.Fatal(err)
		}
		defer res.Body.Close()
		if body, _ := io.ReadAll(res.Body); !strings.Contains(string(body), cue) {
			t.Fatalf("subtitles %q, want a cue at %s", body, cue)
		}
		streams, err := utils.GetMediaStreamsContext(t.Context(), ffmpeg, tv.MediaURL)
		if err != nil {
			t.Fatal(err)
		}
		if streams.Audio[0].Codec != "ac3" || streams.Audio[0].Channels != 6 || streams.Video.Profile == "" || streams.FormatNames[0] != "mpegts" {
			t.Fatalf("sent %+v %+v %+v", streams.FormatNames, streams.Video, streams.Audio)
		}
	}

	playAction(s)
	awaitCast()
	check(0, "00:00:15,000")

	s.setActiveDevice(device)
	s.updateScreenState("Playing")
	old, extracted := s.tvdata, s.subsfile
	prefs.SetString(dlnaConvertPref, "") // for the next cast, not this one
	seekToPosition(s, 10)
	awaitRestart(t, s, old)
	awaitCast()
	check(8, "00:00:07,") // keyframes are at 0, 4, 8...
	if s.subsfile != extracted {
		t.Fatal("seeking extracted the subtitles again")
	}
}
