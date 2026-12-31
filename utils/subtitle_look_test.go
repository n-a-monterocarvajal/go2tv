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
				ctx, cancel := context.WithTimeout(t.Context(), 60*time.Second)
				defer cancel()
				opts := &TranscodeOptions{FFmpegPath: ffmpeg, SubtitleSize: SubtitleSizeMedium, SubtitleLook: look, SeekSeconds: 2, SubsPath: subs}
				if tc.embedded {
					selected, err := EmbeddedSubtitleForBurn(ffmpeg, media, 0)
					if err != nil {
						t.Fatal(err)
					}
					opts.SubsPath, opts.EmbeddedSubtitle = "", selected
				}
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
				frame, err := exec.CommandContext(ctx, ffmpeg, "-v", "error", "-i", out, "-frames:v", "1", "-pix_fmt", "gray", "-f", "rawvideo", "pipe:1").Output()
				if err != nil || len(frame) != 320*180 {
					t.Fatalf("read frame: %d bytes, %v", len(frame), err)
				}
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
