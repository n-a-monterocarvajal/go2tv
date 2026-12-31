package gui

import (
	"fmt"
	"slices"

	"github.com/alexballas/refyne/v2"
	"github.com/alexballas/refyne/v2/lang"
	"github.com/alexballas/refyne/v2/widget"

	"go2tv.app/go2tv/v3/utils"
)

// chromecastBurnSubtitlesPref keeps its historic name; it covers AirPlay too.
const chromecastBurnSubtitlesPref = "BurnChromecastSubtitles"

// The look of subtitles burned while transcoding, on every protocol.
const (
	subtitleScalePref    = "BurnedSubtitleScale"
	subtitlePositionPref = "BurnedSubtitlePosition"
	subtitleColorPref    = "BurnedSubtitleColor"
	subtitleEdgePref     = "BurnedSubtitleEdge"
)

var subtitleScales = []int{50, 60, 70, 80, 90, 100, 115, 130, 150, 175, 200}

// currentSubtitleLook reads the saved look for the next cast.
func currentSubtitleLook() utils.SubtitleLook {
	prefs := fyne.CurrentApp().Preferences()
	return utils.SubtitleLook{
		Scale:    prefs.IntWithFallback(subtitleScalePref, 100),
		Position: utils.SubtitlePosition(prefs.Int(subtitlePositionPref)),
		Color:    utils.SubtitleColor(prefs.Int(subtitleColorPref)),
		Edge:     utils.SubtitleEdge(prefs.Int(subtitleEdgePref)),
	}
}

// newBurnedSubtitleNote tells when the look below has no effect.
func newBurnedSubtitleNote() *widget.Label {
	note := widget.NewLabel(lang.L("Applies only to subtitles Go2TV burns into the video. Otherwise the TV draws them with its own settings."))
	note.Wrapping = fyne.TextWrapWord
	return note
}

func newSubtitleScaleSelect() *widget.Select {
	options := make([]string, len(subtitleScales))
	for i, scale := range subtitleScales {
		options[i] = fmt.Sprintf("%d%%", scale)
	}
	return newSubtitlePrefSelect(options, subtitleScales, subtitleScalePref, currentSubtitleLook().Scale)
}

func newSubtitlePositionSelect() *widget.Select {
	return newSubtitlePrefSelect(
		[]string{lang.L("Bottom"), lang.L("Raised"), lang.L("High")},
		[]int{int(utils.SubtitlePositionBottom), int(utils.SubtitlePositionRaised), int(utils.SubtitlePositionHigh)},
		subtitlePositionPref, int(currentSubtitleLook().Position))
}

func newSubtitleColorSelect() *widget.Select {
	return newSubtitlePrefSelect(
		[]string{lang.L("White"), lang.L("Yellow")},
		[]int{int(utils.SubtitleColorWhite), int(utils.SubtitleColorYellow)},
		subtitleColorPref, int(currentSubtitleLook().Color))
}

func newSubtitleEdgeSelect() *widget.Select {
	return newSubtitlePrefSelect(
		[]string{lang.L("None"), lang.L("Drop shadow"), lang.L("Uniform outline"), lang.L("Dark box")},
		[]int{int(utils.SubtitleEdgeNone), int(utils.SubtitleEdgeShadow), int(utils.SubtitleEdgeOutline), int(utils.SubtitleEdgeBox)},
		subtitleEdgePref, int(currentSubtitleLook().Edge))
}

func newSubtitlePrefSelect(options []string, values []int, pref string, current int) *widget.Select {
	choice := widget.NewSelect(options, nil)
	if i := slices.Index(values, current); i >= 0 {
		choice.SetSelectedIndex(i)
	}
	choice.OnChanged = func(string) {
		fyne.CurrentApp().Preferences().SetInt(pref, values[choice.SelectedIndex()])
	}
	return choice
}

func newChromecastSubtitleSettings(screen *FyneScreen) *wrappingCheck {
	prefs := fyne.CurrentApp().Preferences()
	burn := newWrappingCheck(lang.L("Burn Subtitles (Chromecast/AirPlay)"), nil)
	burn.SetChecked(prefs.BoolWithFallback(chromecastBurnSubtitlesPref, false))
	screen.burnSubtitlesCheck = burn
	screen.updateChromecastSubtitleAvailability(screen.ffmpegStatus())
	// Last: mobile builds Settings before the main window.
	burn.OnChanged = func(enabled bool) {
		prefs.SetBool(chromecastBurnSubtitlesPref, enabled)
		screen.refreshPlaybackReadiness() // the AirPlay note follows the choice
	}
	return burn
}

// Called on the UI thread, alongside the other FFmpeg-dependent controls.
func (screen *FyneScreen) updateChromecastSubtitleAvailability(ffmpegErr error) {
	burn := screen.burnSubtitlesCheck
	if burn == nil {
		return
	}
	if ffmpegErr != nil {
		burn.SetChecked(false)
		fyne.CurrentApp().Preferences().SetBool(chromecastBurnSubtitlesPref, false)
		burn.Disable()
		burn.SetToolTip(lang.L("ffmpeg is required. install it or update ffmpeg path in Settings"))
		return
	}
	burn.Enable()
	burn.SetToolTip(lang.L("Requires transcoding. Preserves ASS/SSA styling and embedded fonts, including torrent subtitles."))
}

// Capture once per load; changing settings must not change a running seek's mode.
func (screen *FyneScreen) captureChromecastSubtitleSettings() {
	prefs := fyne.CurrentApp().Preferences()
	screen.castBurnSubtitles = prefs.BoolWithFallback(chromecastBurnSubtitlesPref, false)
	if screen.castBurnSubtitles && screen.ffmpegStatus() != nil {
		if screen.playbackStartupContext().Err() != nil {
			return
		}
		screen.castBurnSubtitles = false
		prefs.SetBool(chromecastBurnSubtitlesPref, false)
	}
}
