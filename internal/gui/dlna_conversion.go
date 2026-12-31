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

	"go2tv.app/go2tv/v3/soapcalls"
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
	show := func(value string) {
		note.Hidden = value != dlnaConvertAudio
		note.Refresh()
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

	return container.NewVBox(
		newSettingsField(lang.L("Convert for DLNA"), convert),
		note,
		newSettingsField(lang.L("Converted Audio (DLNA)"), audio),
	)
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

// startAtKeyframe moves the start of a copied video back to where it can
// begin, so that the timeline and the subtitles match it.
func startAtKeyframe(ctx context.Context, s *FyneScreen, tv *soapcalls.TVPayload) {
	tv.Conversion.Start = 0
	if !tv.Transcode || !tv.Conversion.CopyVideo || tv.FFmpegSeek <= 0 {
		return
	}
	start, err := utils.KeyframeBefore(ctx, tv.FFmpegPath, tv.MediaPath, tv.FFmpegSeek)
	if err != nil {
		tv.Log().Warn("keyframe not found; subtitles may be off", "error", err)
		start = float64(tv.FFmpegSeek)
	}
	tv.Conversion.Start, tv.FFmpegSeek = start, int(start)
	s.ffmpegSeek.Store(int64(start))
}
