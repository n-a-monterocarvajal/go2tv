//go:build !(android || ios)

package gui

import (
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/alexballas/refyne/v2"
	"github.com/alexballas/refyne/v2/lang"
	"github.com/alexballas/refyne/v2/widget"

	"go2tv.app/go2tv/v3/devices"
	"go2tv.app/go2tv/v3/utils"
)

// selectTestSubtitle picks the track whose label starts with name.
func selectTestSubtitle(t *testing.T, s *FyneScreen, name string) {
	t.Helper()
	i := slices.IndexFunc(s.SelectInternalSubs.Options, func(label string) bool { return strings.HasPrefix(label, name) })
	if i < 0 {
		t.Fatalf("no subtitle track %q in %q", name, s.SelectInternalSubs.Options)
	}
	s.SelectInternalSubs.SetSelectedIndex(i)
}

func TestAutomaticSubtitleOrder(t *testing.T) {
	eng := utils.SubtitleStream{Language: "eng"}
	spa := utils.SubtitleStream{Language: "spa"}
	forced := utils.SubtitleStream{Language: "spa", Forced: true}
	titled := utils.SubtitleStream{Language: "spa", Title: "Español (Forzados)"}
	latin := utils.SubtitleStream{Language: "es-419"}
	french := utils.SubtitleStream{Language: "fre"}
	unknown := utils.SubtitleStream{}
	tt := []struct {
		name, preferred string
		tracks          []utils.SubtitleStream
		want            []int
	}{
		{"no preference keeps file order", "", []utils.SubtitleStream{eng, spa}, []int{0, 1}},
		{"preferred first, the rest as before", "es", []utils.SubtitleStream{eng, unknown, spa}, []int{2, 0, 1}},
		{"full track before a forced one", "es", []utils.SubtitleStream{eng, forced, titled, spa}, []int{3, 1, 2, 0}},
		{"only a forced one", "es", []utils.SubtitleStream{eng, forced}, []int{1, 0}},
		{"regional tag", "es", []utils.SubtitleStream{eng, latin}, []int{1, 0}},
		{"bibliographic code", "fr", []utils.SubtitleStream{eng, french}, []int{1, 0}},
		{"not in the file", "de", []utils.SubtitleStream{eng, spa}, []int{0, 1}},
	}
	for _, tc := range tt {
		t.Run(tc.name, func(t *testing.T) {
			if got := automaticSubtitleOrder(tc.tracks, tc.preferred); !slices.Equal(got, tc.want) {
				t.Fatalf("order %v, want %v", got, tc.want)
			}
		})
	}
}

func TestSubtitleTrackLabels(t *testing.T) {
	newMediaCardTestScreen(t)
	fyne.CurrentApp().Preferences().SetString("Language", "English")
	tracks := []utils.SubtitleStream{
		{Language: "eng", Codec: "subrip"},
		{Language: "spa", Title: "Latin American Spanish", Codec: "ass"},
		{Language: "eng", Title: "SDH", Codec: "subrip"},
		{Language: "eng", Codec: "subrip"},
		{Codec: "hdmv_pgs_subtitle", Bitmap: true},
		{Language: "und", Codec: "dvd_subtitle", Bitmap: true},
	}
	want := []string{"1. English (SRT)", "Latin American Spanish (ASS)", "SDH · English (SRT)", "4. English (SRT)", "Track 5 (PGS)", "Track 6 (VobSub)"}
	if got := subtitleTrackLabels(tracks, true); !slices.Equal(got, want) {
		t.Fatalf("labels %q, want %q", got, want)
	}
	want[4], want[5] = "Track 5 (PGS, needs video conversion)", "Track 6 (VobSub, needs video conversion)"
	if got := subtitleTrackLabels(tracks, false); !slices.Equal(got, want) {
		t.Fatalf("labels %q, want %q", got, want)
	}
}

func TestAutomaticSubtitleNote(t *testing.T) {
	pgs := utils.SubtitleStream{Language: "spa", Codec: "hdmv_pgs_subtitle", Bitmap: true}
	srt := utils.SubtitleStream{Language: "eng", Codec: "subrip"}
	both := []utils.SubtitleStream{pgs, srt}
	const (
		tv     = "Automatic: the TV chooses among the file's tracks"
		images = "Automatic: none. The file's image subtitles need video conversion."
	)
	tt := []struct {
		name, device, convert, codec, want string
		tracks                             []utils.SubtitleStream
		transcode, burn, sidecar           bool
	}{
		{name: "DLNA direct", device: devices.DeviceTypeDLNA, tracks: both, want: tv},
		{name: "DLNA full conversion", device: devices.DeviceTypeDLNA, tracks: both, transcode: true, want: "Automatic: Spanish (PGS)"},
		{name: "DLNA audio only", device: devices.DeviceTypeDLNA, convert: dlnaConvertAudio, tracks: both, transcode: true, want: "Automatic: English (SRT)"},
		{name: "DLNA audio only, images", device: devices.DeviceTypeDLNA, convert: dlnaConvertAudio, tracks: both[:1], transcode: true, want: images},
		{name: "video that cannot be copied", device: devices.DeviceTypeDLNA, convert: dlnaConvertAudio, codec: "mpeg4", tracks: both, transcode: true, want: "Automatic: Spanish (PGS)"},
		{name: "Chromecast text", device: devices.DeviceTypeChromecast, tracks: both, transcode: true, want: "Automatic: English (SRT)"},
		{name: "Chromecast burn", device: devices.DeviceTypeChromecast, tracks: both, transcode: true, burn: true, want: "Automatic: Spanish (PGS)"},
		{name: "AirPlay", device: devices.DeviceTypeAirPlay, tracks: both, burn: true, want: "Automatic: English (SRT)"},
		{name: "file beside the video", device: devices.DeviceTypeDLNA, tracks: both, transcode: true, sidecar: true, want: "Automatic: movie.srt"},
		{name: "none", device: devices.DeviceTypeDLNA, transcode: true, want: "Automatic: no subtitles found"},
	}
	for _, tc := range tt {
		t.Run(tc.name, func(t *testing.T) {
			s, c := newMediaCardTestScreen(t)
			prefs := fyne.CurrentApp().Preferences()
			prefs.SetString("Language", "English")
			prefs.SetString(preferredSubtitlePref, "es")
			prefs.SetString(dlnaConvertPref, tc.convert)
			prefs.SetBool(chromecastBurnSubtitlesPref, tc.burn)
			dir := t.TempDir()
			s.mediafile, s.selectedDeviceType, s.Transcode = filepath.Join(dir, "movie.mkv"), tc.device, tc.transcode
			if tc.sidecar {
				s.subsfile = filepath.Join(dir, "movie.srt")
			}
			if tc.codec == "" {
				tc.codec = "hevc"
			}
			showInternalSubsProbe(s, &utils.MediaStreams{Video: &utils.VideoStream{Codec: tc.codec}, Subtitles: tc.tracks}, nil)
			if !c.automatic.Visible() || c.automatic.Text != tc.want {
				t.Fatalf("note %q (visible %v), want %q", c.automatic.Text, c.automatic.Visible(), tc.want)
			}
			c.subtitles.SetSelected(lang.L(subtitleNone))
			if c.automatic.Visible() {
				t.Fatal("note shown while subtitles are off")
			}
		})
	}
}

// Changing what is converted rewrites the list, which must keep the choice.
func TestSubtitleTrackListFollowsConversion(t *testing.T) {
	s, c := newMediaCardTestScreen(t)
	fyne.CurrentApp().Preferences().SetString("Language", "English")
	s.mediafile, s.Transcode, s.selectedDeviceType = "movie.mkv", true, devices.DeviceTypeDLNA
	s.dlnaConversionPanel = newDLNAConversionPanel(s.refreshSubtitleTracks)
	showInternalSubsProbe(s, &utils.MediaStreams{Video: &utils.VideoStream{Codec: "hevc"}, Subtitles: []utils.SubtitleStream{
		{Language: "eng", Codec: "subrip"}, {Language: "spa", Codec: "hdmv_pgs_subtitle", Bitmap: true}}}, nil)
	c.subtitles.SetSelected(lang.L(subtitleEmbedded))
	s.SelectInternalSubs.SetSelected("Spanish (PGS)")
	columns := s.dlnaConversionPanel.Objects[0].(*fyne.Container)
	columns.Objects[0].(*fyne.Container).Objects[0].(*widget.Select).SetSelected(lang.L("Audio only"))
	if got := s.SelectInternalSubs.Selected; got != "Spanish (PGS, needs video conversion)" || !slices.Contains(s.SelectInternalSubs.Options, got) {
		t.Fatalf("selected %q of %q", got, s.SelectInternalSubs.Options)
	}
}

func TestPreferredSubtitleLanguageIsCast(t *testing.T) {
	ffmpeg, err := exec.LookPath("ffmpeg")
	if err != nil {
		t.Skip("ffmpeg unavailable")
	}
	dir := t.TempDir()
	source := createEmbeddedSubtitleTestMedia(t, ffmpeg, dir, "srt")
	media := filepath.Join(dir, "languages.mkv")
	if output, err := exec.Command(ffmpeg, "-nostdin", "-loglevel", "error", "-i", source, "-map", "0", "-c", "copy",
		"-metadata:s:s:0", "language=eng", "-metadata:s:s:1", "language=spa", media).CombinedOutput(); err != nil {
		t.Fatalf("tag languages: %v: %s", err, output)
	}
	s, _ := newMediaCardTestScreen(t)
	s.ffmpegPath = ffmpeg
	t.Cleanup(func() {
		for _, path := range s.tempFiles {
			_ = os.Remove(path)
		}
	})
	if err := selectTestMedia(s, media); err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct{ preferred, want string }{{"es", "Second caption"}, {"", "First caption"}} {
		fyne.CurrentApp().Preferences().SetString(preferredSubtitlePref, tc.preferred)
		if err := prepareDesktopSubtitles(s, media, false, true); err != nil {
			t.Fatal(err)
		}
		if body, _ := os.ReadFile(s.subsfile); !strings.Contains(string(body), tc.want) {
			t.Fatalf("preferred %q cast %q, want %q", tc.preferred, body, tc.want)
		}
	}
}
