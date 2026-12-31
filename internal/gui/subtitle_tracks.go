//go:build !(android || ios)

package gui

import (
	"cmp"
	"fmt"
	"path/filepath"
	"slices"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/alexballas/refyne/v2"
	"github.com/alexballas/refyne/v2/lang"
	"github.com/alexballas/refyne/v2/widget"
	"golang.org/x/text/collate"
	"golang.org/x/text/language"
	"golang.org/x/text/language/display"

	"go2tv.app/go2tv/v3/devices"
	"go2tv.app/go2tv/v3/utils"
)

// preferredSubtitlePref is an ISO 639-1 code; empty follows the file's order.
const preferredSubtitlePref = "PreferredSubtitleLanguage"

var preferredSubtitleLanguages = []string{
	"ar", "bg", "ca", "cs", "da", "de", "el", "en", "es", "fi", "fr", "he", "hi", "hr", "hu", "id",
	"it", "ja", "ko", "nl", "no", "pl", "pt", "ro", "ru", "sk", "sr", "sv", "th", "tr", "uk", "vi", "zh",
}

func preferredSubtitleLanguage() string {
	return fyne.CurrentApp().Preferences().String(preferredSubtitlePref)
}

func newPreferredSubtitleSelect(s *FyneScreen) *widget.Select {
	codes := slices.Clone(preferredSubtitleLanguages)
	order := collate.New(radioDisplayLanguage()) // accented names among their letter
	slices.SortFunc(codes, func(a, b string) int {
		return order.CompareString(subtitleLanguageName(a), subtitleLanguageName(b))
	})
	codes = slices.Insert(codes, 0, "")
	names := []string{lang.L("No preference")}
	for _, code := range codes[1:] {
		names = append(names, subtitleLanguageName(code))
	}
	choice := widget.NewSelect(names, nil)
	choice.SetSelectedIndex(max(slices.Index(codes, preferredSubtitleLanguage()), 0))
	choice.OnChanged = func(string) {
		fyne.CurrentApp().Preferences().SetString(preferredSubtitlePref, codes[choice.SelectedIndex()])
		s.refreshSubtitleTracks()
	}
	return choice
}

// subtitleLanguageName names a language tag in the language of the UI.
func subtitleLanguageName(code string) string {
	tag, err := language.Parse(code)
	if err != nil || tag == language.Und {
		return ""
	}
	name := display.Languages(radioDisplayLanguage()).Name(tag)
	first, size := utf8.DecodeRuneInString(name)
	return string(unicode.ToUpper(first)) + name[size:]
}

// automaticSubtitleOrder lists tracks in the order Automatic tries them: those
// in the preferred language first, forced ones last among them.
func automaticSubtitleOrder(tracks []utils.SubtitleStream, preferred string) []int {
	order := make([]int, len(tracks))
	for i := range order {
		order[i] = i
	}
	base, err := language.ParseBase(preferred)
	if err != nil {
		return order
	}
	rank := func(track utils.SubtitleStream) int {
		tag, err := language.Parse(track.Language)
		if err != nil {
			return 2
		}
		got, confidence := tag.Base()
		switch code := got.String(); {
		case confidence == language.No:
			return 2
		case got != base && (base.String() != "no" || (code != "nb" && code != "nn")):
			return 2
		}
		title := strings.ToLower(track.Title)
		if track.Forced || strings.Contains(title, "forced") || strings.Contains(title, "forzad") {
			return 1
		}
		return 0
	}
	slices.SortStableFunc(order, func(a, b int) int { return cmp.Compare(rank(tracks[a]), rank(tracks[b])) })
	return order
}

// automaticSubtitleTracks is automaticSubtitleOrder for the selected media.
// Called on the UI thread.
func (s *FyneScreen) automaticSubtitleTracks() []int {
	if s.probedStreams == nil {
		return nil
	}
	return automaticSubtitleOrder(s.probedStreams.Subtitles, preferredSubtitleLanguage())
}

func subtitleFormat(codec string) string {
	switch codec {
	case "subrip":
		return "SRT"
	case "webvtt":
		return "WebVTT"
	case "mov_text":
		return "TX3G"
	case "hdmv_pgs_subtitle":
		return "PGS"
	case "dvd_subtitle":
		return "VobSub"
	case "dvb_subtitle":
		return "DVB"
	case "":
		return "?"
	}
	return strings.ToUpper(codec)
}

// subtitleTrackLabels names each track by title, language and format. Every
// label is unique, as the picker finds the track by it. images tells whether
// the next cast can show image subtitles.
func subtitleTrackLabels(tracks []utils.SubtitleStream, images bool) []string {
	labels := make([]string, len(tracks))
	seen := map[string]int{}
	for i, track := range tracks {
		name, spoken := track.Title, subtitleLanguageName(track.Language)
		switch {
		case name == "" && spoken == "":
			name = fmt.Sprintf(lang.L("Track %d"), i+1)
		case name == "":
			name = spoken
		case !strings.Contains(strings.ToLower(name), strings.ToLower(spoken)):
			name += " · " + spoken
		}
		format := "%s (%s)"
		if track.Bitmap && !images {
			format = lang.L("%s (%s, needs video conversion)")
		}
		labels[i] = fmt.Sprintf(format, name, subtitleFormat(track.Codec))
		seen[labels[i]]++
	}
	for i, label := range labels {
		if seen[label] > 1 {
			labels[i] = fmt.Sprintf("%d. %s", i+1, label)
		}
	}
	return labels
}

// showsImageSubtitles reports whether a cast started now draws subtitles into
// the video, the only way to show image ones. automatic is for a track the user
// did not pick, which AirPlay never burns.
func (s *FyneScreen) showsImageSubtitles(automatic bool) bool {
	prefs := fyne.CurrentApp().Preferences()
	burn := prefs.Bool(chromecastBurnSubtitlesPref)
	switch s.selectedDeviceType {
	case devices.DeviceTypeChromecast:
		return s.Transcode && burn
	case devices.DeviceTypeAirPlay:
		return burn && !automatic
	}
	if !s.Transcode {
		return false
	}
	copied := utils.Conversion{CopyVideo: prefs.String(dlnaConvertPref) == dlnaConvertAudio}
	return s.probedStreams == nil || !copied.For(s.probedStreams).CopyVideo
}

// refreshSubtitleTracks updates the embedded tracks and the note on what
// Automatic uses, which depend on the device and on what is converted. Called
// on the UI thread.
func (s *FyneScreen) refreshSubtitleTracks() {
	c := s.mediaSelection
	if c == nil {
		return
	}
	if picker := s.SelectInternalSubs; s.probedStreams != nil && len(s.probedStreams.Subtitles) == len(picker.Options) {
		if labels := subtitleTrackLabels(s.probedStreams.Subtitles, s.showsImageSubtitles(false)); !slices.Equal(labels, picker.Options) {
			selected := picker.SelectedIndex()
			picker.Options = labels
			if selected >= 0 {
				picker.Selected = labels[selected] // same track, so no OnChanged
			}
			picker.Refresh()
		}
	}
	note := ""
	if c.subtitles.Selected == lang.L(subtitleAutomatic) && !c.subtitles.Disabled() {
		note = s.automaticSubtitleNote()
	}
	if note == c.automatic.Text {
		return
	}
	c.automatic.SetText(note)
	setSelectionVisible(c.automatic, note != "")
	c.content.Refresh()
}

// automaticSubtitleNote tells what Automatic uses in a cast started now, or ""
// when that is not known.
func (s *FyneScreen) automaticSubtitleNote() string {
	if s.mediafile == "" || s.Screencast || s.ExternalMediaURL.Checked || torrentMediaSelected(s) ||
		(s.rtmpServerCheck != nil && s.rtmpServerCheck.Checked) {
		return ""
	}
	if s.subsfile != "" && !slices.Contains(s.tempFiles, s.subsfile) {
		return fmt.Sprintf(lang.L("Automatic: %s"), filepath.Base(s.subsfile))
	}
	if s.probedStreams == nil {
		return ""
	}
	tracks := s.probedStreams.Subtitles
	dlna := s.selectedDeviceType == devices.DeviceTypeDLNA || s.selectedDeviceType == ""
	switch {
	case len(tracks) == 0:
		return lang.L("Automatic: no subtitles found")
	case dlna && !s.Transcode:
		return lang.L("Automatic: the TV chooses among the file's tracks")
	}
	images := s.showsImageSubtitles(true)
	for _, i := range s.automaticSubtitleTracks() {
		if images || !tracks[i].Bitmap {
			return fmt.Sprintf(lang.L("Automatic: %s"), subtitleTrackLabels(tracks, true)[i])
		}
	}
	return lang.L("Automatic: none. The file's image subtitles need video conversion.")
}
