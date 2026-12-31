//go:build !(android || ios)

package gui

import (
	"context"
	"errors"
	"fmt"
	"os"
	"slices"
	"strings"

	"github.com/alexballas/refyne/v2"
	"github.com/alexballas/refyne/v2/container"
	"github.com/alexballas/refyne/v2/lang"
	"github.com/alexballas/refyne/v2/theme"
	"github.com/alexballas/refyne/v2/widget"
	"golang.org/x/text/language"
	"golang.org/x/text/message"

	"go2tv.app/go2tv/v3/devices"
	"go2tv.app/go2tv/v3/internal/logging"
	"go2tv.app/go2tv/v3/internal/mediasource"
	"go2tv.app/go2tv/v3/utils"
)

const (
	dlnaConvertPref  = "DLNAConvert"
	dlnaSurroundPref = "DLNASurround"
	dlnaWholePref    = "DLNAWholeFile"

	dlnaConvertAudio = "Audio"
	dlnaConvertVideo = "Video"

	convertVideoHint = "Set Convert for DLNA to Video and audio to show these subtitles, or select an external text subtitle file."
)

// dlnaConversionPanel also follows the conversion of a whole file.
type dlnaConversionPanel struct {
	*fyne.Container
	whole    *widget.Check
	space    *widget.Label // disk space for the selected file, or why it is not needed
	progress *widget.ProgressBar
}

// newDLNAConversionPanel chooses what Transcode converts in the next DLNA cast.
// It sits under Transcode and starts from the last choice made. changed, if any,
// runs after a new choice of what to convert.
func newDLNAConversionPanel(changed func()) *dlnaConversionPanel {
	prefs := fyne.CurrentApp().Preferences()
	note := widget.NewLabel(lang.L("The TV draws the subtitles with its own settings, so the subtitle size and style chosen in Settings don't apply. Image subtitles (PGS, VobSub) can't be shown this way. Subtitles inside a torrent are shown once its download is complete. Converting before casting takes a few minutes and as much free disk space as the file, but the TV can then seek and keep the subtitles in time."))
	note.Wrapping = fyne.TextWrapWord
	note.SizeName = theme.SizeNameCaptionText

	values := []string{"", dlnaConvertAudio, dlnaConvertVideo}
	convert := widget.NewSelect([]string{lang.L("Video and audio"), lang.L("Audio only"), lang.L("Video only")}, nil)
	audio := widget.NewSelect([]string{lang.L("Stereo (AAC)"), lang.L("Up to 5.1 (Dolby Digital)")}, nil)
	space, progress := widget.NewLabel(""), widget.NewProgressBar()
	space.Wrapping, space.SizeName = fyne.TextWrapWord, theme.SizeNameCaptionText
	space.Hide()
	progress.Hide()
	whole := widget.NewCheck(lang.L("Convert complete files before casting"), func(on bool) { prefs.SetBool(dlnaWholePref, on) })
	whole.SetChecked(prefs.BoolWithFallback(dlnaWholePref, true))
	panel := container.NewVBox(
		container.NewGridWithColumns(2,
			container.NewBorder(nil, nil, widget.NewLabel(lang.L("Convert for DLNA")), nil, convert),
			container.NewBorder(nil, nil, widget.NewLabel(lang.L("Converted audio")), nil, audio),
		),
		whole,
		space,
		progress,
		note,
	)
	show := func(value string) {
		note.Hidden = value != dlnaConvertAudio
		whole.Hidden = note.Hidden
		space.Hidden = note.Hidden || space.Text == ""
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
		if changed != nil {
			changed()
		}
	}
	audio.SetSelectedIndex(0)
	if prefs.Bool(dlnaSurroundPref) {
		audio.SetSelectedIndex(1)
	}
	audio.OnChanged = func(string) { prefs.SetBool(dlnaSurroundPref, audio.SelectedIndex() == 1) }

	return &dlnaConversionPanel{panel, whole, space, progress}
}

// refreshDLNAConversionPanel shows the panel while Transcode is on and no other
// kind of device is selected. Cast Desktop has its own conversion. Called on
// the UI thread.
func (s *FyneScreen) refreshDLNAConversionPanel() {
	s.refreshSubtitleTracks()
	if s.dlnaConversionPanel == nil {
		return
	}
	dlna := s.selectedDeviceType == devices.DeviceTypeDLNA || s.selectedDeviceType == ""
	if !s.Transcode || !dlna || s.Screencast {
		s.dlnaConversionPanel.Hide()
		return
	}
	s.refreshConversionSpace()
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

// refreshConversionSpace estimates the disk space for converting the selected
// file first, which an unfinished torrent cannot do. Called on the UI thread.
func (s *FyneScreen) refreshConversionSpace() {
	panel := s.dlnaConversionPanel
	if panel == nil {
		return
	}
	text := ""
	_, torrent := mediasource.Lookup(s.mediafile)
	downloading := torrent && !mediasource.Complete(s.mediafile)
	if downloading {
		panel.whole.Disable()
		text = lang.L("This torrent is cast while it downloads. At 100%, it can be converted first and its own subtitles can be shown.")
	} else {
		panel.whole.Enable()
	}
	if size := conversionSize(s.mediafile); size > 0 && !downloading && s.mediaKindForPath(s.mediafile) == "video" {
		free, known := utils.FreeDiskSpace(os.TempDir())
		switch {
		case !known:
			text = fmt.Sprintf(lang.L("Temporary disk space: about %s"), diskSize(size))
		case free < size+conversionSpaceMargin:
			text = fmt.Sprintf(lang.L("Not enough disk space to convert before casting: about %s needed, %s free. The file is converted while casting."), diskSize(size), diskSize(free))
		default:
			text = fmt.Sprintf(lang.L("Temporary disk space: about %s (%s free)"), diskSize(size), diskSize(free))
		}
	}
	panel.space.SetText(text)
	panel.space.Hidden = text == "" || fyne.CurrentApp().Preferences().String(dlnaConvertPref) != dlnaConvertAudio
	panel.Refresh()
}

// conversionSpaceMargin stays free, as the size is an estimate and the disk is
// often the system's.
const conversionSpaceMargin = 1 << 30

// conversionSize estimates a conversion of only the audio by the size of the
// original, as the video makes up most of it. It is 0 when unknown.
func conversionSize(path string) int64 {
	if source, torrent := mediasource.Lookup(path); torrent {
		return source.Size()
	}
	if info, err := os.Stat(path); err == nil && info.Mode().IsRegular() {
		return info.Size()
	}
	return 0
}

// diskSize writes decimals as the system region does.
func diskSize(bytes int64) string {
	return message.NewPrinter(language.Make(lang.SystemLocale().String())).Sprintf("%.1f GB", float64(bytes)/1e9)
}

var errConvertsWholeFile = errors.New("the next file is converted before casting")

// convertsWholeFile reports whether a cast of path waits for its conversion to
// finish. A live stream has no duration or byte ranges, so the TV cannot seek
// it, and some TVs skip its opening, which leaves the subtitles late.
func convertsWholeFile(conversion utils.Conversion, path string) bool {
	if !conversion.CopyVideo || !fyne.CurrentApp().Preferences().BoolWithFallback(dlnaWholePref, true) {
		return false
	}
	if _, torrent := mediasource.Lookup(path); torrent && !mediasource.Complete(path) {
		return false
	}
	return conversionSize(path) > 0
}

// convertedFile is the last whole file converted, kept for casting it again.
type convertedFile struct {
	key, file string
	streams   *utils.MediaStreams
}

// convertWholeFile returns path converted to a temporary file, and what is in
// it. It returns "" on failure, as when the disk is full: the cast can still
// convert while playing. Call it off the UI thread.
func (s *FyneScreen) convertWholeFile(ctx context.Context, path string, audioTrack int, conversion utils.Conversion, duration float64) (string, *utils.MediaStreams) {
	conversion.Start = 0
	key := fmt.Sprint(path, audioTrack, conversion)
	if info, err := os.Stat(path); err == nil {
		key = fmt.Sprint(key, info.Size(), info.ModTime().UnixNano())
	}
	last := s.convertedFile
	if last.key == key {
		if _, err := os.Stat(last.file); err == nil {
			return last.file, last.streams
		}
	}
	if last.file != "" {
		_ = os.Remove(last.file) // only one: they are large
	}
	s.convertedFile = convertedFile{}
	if free, known := utils.FreeDiskSpace(os.TempDir()); known && free < conversionSize(path)+conversionSpaceMargin {
		logging.NewJSON(s.Debug).Debug("no disk space to convert the whole file", "free", free)
		fyne.Do(s.refreshConversionSpace)
		return "", nil
	}

	s.showConversionProgress(lang.L("Converting Audio"), 0, true)
	defer s.showConversionProgress(lang.L("Play"), 0, false)
	shown := 0.0
	file, err := utils.ConvertFile(ctx, s.ffmpegPath, path, audioTrack, conversion, func(seconds float64) {
		if duration <= 0 {
			return
		}
		if done := min(seconds/duration, 1); done >= shown+0.01 {
			shown = done
			s.showConversionProgress(lang.L("Converting Audio"), done, true)
		}
	})
	if err != nil {
		logging.NewJSON(s.Debug).Debug("whole file conversion failed", "error", err)
		return "", nil
	}
	streams, _ := utils.GetMediaStreamsContext(ctx, s.ffmpegPath, file)
	if streams == nil {
		streams = &utils.MediaStreams{}
	}
	fyne.DoAndWait(func() { s.tempFiles = append(s.tempFiles, file) })
	s.convertedFile = convertedFile{key, file, streams}
	return file, streams
}

// showConversionProgress moves the bar in the panel. button is what Play says
// meanwhile.
func (s *FyneScreen) showConversionProgress(button string, done float64, converting bool) {
	fyne.Do(func() {
		s.PlayPause.SetText(button + "   ")
		if panel := s.dlnaConversionPanel; panel != nil {
			panel.progress.SetValue(done)
			panel.progress.Hidden = !converting
			panel.Refresh()
		}
	})
}
