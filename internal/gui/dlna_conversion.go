//go:build !(android || ios)

package gui

import (
	"context"
	"slices"
	"strings"

	"github.com/alexballas/refyne/v2"
	"github.com/alexballas/refyne/v2/container"
	"github.com/alexballas/refyne/v2/lang"
	"github.com/alexballas/refyne/v2/widget"

	"go2tv.app/go2tv/v3/utils"
)

const (
	dlnaConvertPref  = "DLNAConvert"
	dlnaSurroundPref = "DLNASurround"

	dlnaConvertAudio = "Audio"
	dlnaConvertVideo = "Video"

	convertVideoHint = "Set Convert for DLNA to Video and audio in Settings → Playback to show these subtitles, or select an external text subtitle file."
)

// newDLNAConversionSettings chooses what Transcode converts on DLNA devices.
func newDLNAConversionSettings() fyne.CanvasObject {
	prefs := fyne.CurrentApp().Preferences()
	note := widget.NewLabel(lang.L("The TV draws the subtitles with its own settings, so the subtitle size and style chosen here don't apply. Image subtitles (PGS, VobSub) can't be shown this way."))
	note.Wrapping = fyne.TextWrapWord

	values := []string{"", dlnaConvertAudio, dlnaConvertVideo}
	convert := widget.NewSelect([]string{lang.L("Video and audio"), lang.L("Audio only"), lang.L("Video only")}, nil)
	audio := widget.NewSelect([]string{lang.L("Stereo (AAC)"), lang.L("Up to 5.1 (Dolby Digital)")}, nil)
	box := container.NewVBox(
		newSettingsField(lang.L("Convert for DLNA"), convert),
		note,
		newSettingsField(lang.L("Converted Audio (DLNA)"), audio),
	)
	show := func(value string) {
		note.Hidden = value != dlnaConvertAudio
		// Wrap to the row's width before the layout asks for the height.
		note.Resize(fyne.NewSize(box.Size().Width, note.Size().Height))
		box.Refresh()
		if value == dlnaConvertVideo {
			audio.Disable()
		} else {
			audio.Enable()
		}
	}
	current := prefs.String(dlnaConvertPref)
	convert.SetSelectedIndex(max(slices.Index(values, current), 0))
	show(current)
	convert.OnChanged = func(string) {
		value := values[convert.SelectedIndex()]
		prefs.SetString(dlnaConvertPref, value)
		show(value)
	}
	audio.SetSelectedIndex(0)
	if prefs.Bool(dlnaSurroundPref) {
		audio.SetSelectedIndex(1)
	}
	audio.OnChanged = func(string) { prefs.SetBool(dlnaSurroundPref, audio.SelectedIndex() == 1) }

	return box
}

// dlnaConversion is the user's choice for a transcode of the media at path,
// less the copies its codecs rule out.
func (s *FyneScreen) dlnaConversion(ctx context.Context, path, mediaType string) utils.Conversion {
	if !strings.HasPrefix(mediaType, "video/") {
		return utils.Conversion{}
	}
	prefs := fyne.CurrentApp().Preferences()
	convert := prefs.String(dlnaConvertPref)
	conversion := utils.Conversion{Surround: prefs.Bool(dlnaSurroundPref)}
	if convert == "" {
		return conversion
	}
	streams, err := utils.GetMediaStreamsContext(ctx, s.ffmpegPath, path)
	if err != nil {
		return conversion // unknown codecs: converting always works
	}
	conversion.CopyVideo, conversion.CopyAudio = convert == dlnaConvertAudio, convert == dlnaConvertVideo
	return conversion.For(streams)
}

// atKeyframe is conversion for a cast from seconds on. A copied video starts at
// the keyframe before, which the timeline and the subtitles have to match.
func (s *FyneScreen) atKeyframe(ctx context.Context, conversion utils.Conversion, path string, seconds int) (utils.Conversion, int) {
	conversion.Start = 0
	if !conversion.CopyVideo || seconds <= 0 {
		return conversion, seconds
	}
	start, err := utils.KeyframeBefore(ctx, s.ffmpegPath, path, seconds)
	if err != nil {
		start = float64(seconds) // FFmpeg finds one; subtitles may be off
	}
	conversion.Start = start
	return conversion, int(start)
}
