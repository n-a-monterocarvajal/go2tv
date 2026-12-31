//go:build !(android || ios)

package gui

import (
	"context"
	"slices"
	"strings"

	"github.com/alexballas/refyne/v2"
	"github.com/alexballas/refyne/v2/container"
	"github.com/alexballas/refyne/v2/lang"
	"github.com/alexballas/refyne/v2/theme"
	"github.com/alexballas/refyne/v2/widget"

	"go2tv.app/go2tv/v3/devices"
	"go2tv.app/go2tv/v3/utils"
)

const (
	dlnaConvertPref  = "DLNAConvert"
	dlnaSurroundPref = "DLNASurround"

	dlnaConvertAudio = "Audio"
	dlnaConvertVideo = "Video"

	convertVideoHint = "Set Convert for DLNA to Video and audio to show these subtitles, or select an external text subtitle file."
)

// newDLNAConversionPanel chooses what Transcode converts in the next DLNA cast.
// It sits under Transcode and starts from the last choice made.
func newDLNAConversionPanel() fyne.CanvasObject {
	prefs := fyne.CurrentApp().Preferences()
	note := widget.NewLabel(lang.L("The TV draws the subtitles with its own settings, so the subtitle size and style chosen in Settings don't apply. Image subtitles (PGS, VobSub) can't be shown this way. Subtitles inside a torrent are shown once its download is complete."))
	note.Wrapping = fyne.TextWrapWord
	note.SizeName = theme.SizeNameCaptionText

	values := []string{"", dlnaConvertAudio, dlnaConvertVideo}
	convert := widget.NewSelect([]string{lang.L("Video and audio"), lang.L("Audio only"), lang.L("Video only")}, nil)
	audio := widget.NewSelect([]string{lang.L("Stereo (AAC)"), lang.L("Up to 5.1 (Dolby Digital)")}, nil)
	panel := container.NewVBox(
		container.NewGridWithColumns(2,
			container.NewBorder(nil, nil, widget.NewLabel(lang.L("Convert for DLNA")), nil, convert),
			container.NewBorder(nil, nil, widget.NewLabel(lang.L("Converted audio")), nil, audio),
		),
		note,
	)
	show := func(value string) {
		note.Hidden = value != dlnaConvertAudio
		// Wrap to the panel's width before the layout asks for the height.
		note.Resize(fyne.NewSize(panel.Size().Width, note.Size().Height))
		panel.Refresh()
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

	return panel
}

// refreshDLNAConversionPanel shows the panel while Transcode is on and no other
// kind of device is selected. Cast Desktop has its own conversion. Called on
// the UI thread.
func (s *FyneScreen) refreshDLNAConversionPanel() {
	if s.dlnaConversionPanel == nil {
		return
	}
	dlna := s.selectedDeviceType == devices.DeviceTypeDLNA || s.selectedDeviceType == ""
	if !s.Transcode || !dlna || s.Screencast {
		s.dlnaConversionPanel.Hide()
		return
	}
	s.dlnaConversionPanel.Show()
	if s.mainScroll != nil {
		// The window opens as tall as its content without the panel.
		s.mainScroll.ScrollToBottom()
	}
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
