package utils

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
	"time"
)

const lookASS = `[Script Info]
ScriptType: v4.00+
PlayResX: 640
PlayResY: 360

[V4+ Styles]
Format: Name, Fontname, Fontsize, PrimaryColour, SecondaryColour, OutlineColour, BackColour, Bold, Italic, Underline, StrikeOut, ScaleX, ScaleY, Spacing, Angle, BorderStyle, Outline, Shadow, Alignment, MarginL, MarginR, MarginV, Encoding
Style: Default,Go Mono,40,&H00FFFFFF,&H000000FF,&H00000000,&H00000000,0,0,0,0,100,100,0,0,1,0,0,2,5,5,20,1

[Events]
Format: Layer, Start, End, Style, Name, MarginL, MarginR, MarginV, Effect, Text
Dialogue: 0,0:00:00.00,0:00:14.00,Default,,0,0,0,,HHHH
`

// Captions of every kind must follow the chosen size, over the real transcode.
func TestBurnedSubtitleScaleWithFFmpeg(t *testing.T) {
	const srt = "1\n00:00:00,000 --> 00:00:14,000\nHHHH\n"
	tt := []struct {
		name, script, extension string
		embedded                bool
	}{
		{name: "external SRT", script: srt, extension: ".srt"},
		{name: "external ASS", script: lookASS, extension: ".ass"},
		{name: "embedded SRT", script: srt, extension: ".srt", embedded: true},
		{name: "embedded ASS", script: lookASS, extension: ".ass", embedded: true},
	}
	for _, tc := range tt {
		t.Run(tc.name, func(t *testing.T) {
			ffmpeg, media, subs := styledSubtitleScriptFixture(t, tc.script, tc.extension)
			if !ffmpegFilterAvailable(ffmpeg, "scale2ref") {
				t.Skip("overlay filters unavailable")
			}
			height := func(look SubtitleLook) int {
				t.Helper()
				opts := &TranscodeOptions{FFmpegPath: ffmpeg, SubtitleSize: SubtitleSizeMedium, SubtitleLook: look, SeekSeconds: 2, SubsPath: subs}
				if tc.embedded {
					selected, err := EmbeddedSubtitleForBurn(ffmpeg, media, 0)
					if err != nil {
						t.Fatal(err)
					}
					opts.SubsPath, opts.EmbeddedSubtitle = "", selected
				}
				frame := burnedFrame(t, media, opts, "gray", 1)
				rows := 0
				for y := range 180 {
					for _, pixel := range frame[y*320 : (y+1)*320] {
						if pixel > 120 {
							rows++
							break
						}
					}
				}
				return rows
			}
			normal, half, double := height(SubtitleLook{}), height(SubtitleLook{Scale: 50}), height(SubtitleLook{Scale: 200})
			t.Logf("text rows: 50%%=%d 100%%=%d 200%%=%d", half, normal, double)
			if normal == 0 || half > normal*7/10 || double < normal*16/10 {
				t.Fatalf("size ignored: 50%%=%d 100%%=%d 200%%=%d", half, normal, double)
			}
		})
	}
}

// Raised captions must leave more room below them, over the real transcode.
func TestBurnedSubtitlePositionAndColorWithFFmpeg(t *testing.T) {
	ffmpeg, media, _ := styledSubtitleScriptFixture(t, "1\n00:00:00,000 --> 00:00:14,000\nHHHH\n", ".srt")
	if !ffmpegFilterAvailable(ffmpeg, "scale2ref") {
		t.Skip("overlay filters unavailable")
	}
	selected, err := EmbeddedSubtitleForBurn(ffmpeg, media, 0)
	if err != nil {
		t.Fatal(err)
	}
	// render returns the last text row and whether the text is yellow.
	render := func(look SubtitleLook) (int, bool) {
		t.Helper()
		frame := burnedFrame(t, media, &TranscodeOptions{FFmpegPath: ffmpeg, SubtitleSize: SubtitleSizeMedium, SubtitleLook: look, EmbeddedSubtitle: selected}, "rgb24", 3)
		bottom, red, blue := 0, 0, 0
		for i := 0; i < len(frame); i += 3 {
			if frame[i] > 150 && frame[i+1] > 150 {
				bottom = i / 3 / 320
				red += int(frame[i])
				blue += int(frame[i+2])
			}
		}
		return bottom, blue < red*7/10
	}
	for _, effect := range []SubtitleEffect{SubtitleEffectOutline, SubtitleEffectShadow, SubtitleEffectBox, SubtitleEffectNone} {
		low, yellow := render(SubtitleLook{Effect: effect})
		if low == 0 || yellow {
			t.Fatalf("effect %d: row %d, yellow %v; want white text", effect, low, yellow)
		}
		raised, yellow := render(SubtitleLook{Effect: effect, Position: SubtitlePositionRaised, Color: SubtitleColorYellow})
		high, _ := render(SubtitleLook{Effect: effect, Position: SubtitlePositionHigh})
		if !yellow || raised >= low || high >= raised {
			t.Fatalf("effect %d: yellow %v, bottom rows %d, %d, %d; want each higher", effect, yellow, low, raised, high)
		}
	}
}

// burnedFrame returns the first frame of a 320x180 DLNA transcode.
func burnedFrame(t *testing.T, media string, opts *TranscodeOptions, format string, channels int) []byte {
	t.Helper()
	ctx, cancel := context.WithTimeout(t.Context(), 60*time.Second)
	defer cancel()
	out := filepath.Join(t.TempDir(), "out.ts")
	file, err := os.Create(out)
	if err != nil {
		t.Fatal(err)
	}
	defer file.Close()
	var command exec.Cmd
	if err := serveDLNATranscodedStream(ctx, file, media, &command, opts, opts.Log()); err != nil {
		t.Fatal(err)
	}
	frame, err := exec.CommandContext(ctx, opts.FFmpegPath, "-v", "error", "-i", out, "-frames:v", "1", "-pix_fmt", format, "-f", "rawvideo", "pipe:1").Output()
	if err != nil || len(frame) != 320*180*channels {
		t.Fatalf("read frame: %d bytes, %v", len(frame), err)
	}
	return frame
}
