package utils

import (
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"go2tv.app/go2tv/v3/internal/mediasource"
)

type stubTorrent struct{ mediasource.Source }

func TestConversionFor(t *testing.T) {
	tt := []struct {
		name         string
		video, audio string
		want         Conversion
	}{
		{"hevc and dts", "hevc", "dts", Conversion{CopyVideo: true, CopyAudio: true}},
		{"no MPEG-TS video", "av1", "aac", Conversion{CopyAudio: true}},
		{"no MPEG-TS audio", "h264", "flac", Conversion{CopyVideo: true}},
	}
	for _, tc := range tt {
		t.Run(tc.name, func(t *testing.T) {
			streams := &MediaStreams{Video: &VideoStream{Codec: tc.video}, Audio: []AudioStream{{Codec: tc.audio}}}
			if got := (Conversion{CopyVideo: true, CopyAudio: true}).For(streams); got != tc.want {
				t.Fatalf("got %+v, want %+v", got, tc.want)
			}
		})
	}
}

func TestShiftSRT(t *testing.T) {
	srt := []byte("1\n00:00:01,000 --> 00:00:02,000\ngone\n\n2\n00:00:11,500 --> 00:00:14,000\n<i>stays</i>\n")
	got, ok := ShiftSRT(t.Context(), srt, 12.125)
	if want := "1\n00:00:00,000 --> 00:00:01,875\n<i>stays</i>\n\n"; !ok || string(got) != want {
		t.Fatalf("got %q %v, want %q", got, ok, want)
	}
	if _, ok := ShiftSRT(t.Context(), srt, 60); ok {
		t.Fatal("captions left after the last one")
	}
}

// The case this exists for: 10-bit HEVC with DTS 5.1 and embedded subtitles.
func TestDLNAConversionWithFFmpeg(t *testing.T) {
	ffmpeg, err := exec.LookPath("ffmpeg")
	if err != nil {
		t.Skip("ffmpeg required")
	}
	dir := t.TempDir()
	media := filepath.Join(dir, "movie.mkv")
	srt := "1\n00:00:01,000 --> 00:00:02,000\nfirst\n\n2\n00:00:07,000 --> 00:00:08,000\nsecond\n"
	// Keyframes every 4 s, with B-frames.
	cmd := exec.CommandContext(t.Context(), ffmpeg, "-v", "error", "-f", "lavfi", "-i", "testsrc2=s=320x180:r=25:d=10",
		"-f", "lavfi", "-i", "sine=d=10", "-f", "srt", "-i", "pipe:0", "-map", "0", "-map", "1", "-map", "2",
		"-c:v", "libx265", "-x265-params", "keyint=100:min-keyint=100:scenecut=0:log-level=error", "-pix_fmt", "yuv420p10le",
		"-c:a", "dca", "-strict", "-2", "-ac", "6", "-c:s", "srt", media)
	cmd.Stdin = strings.NewReader(srt)
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Skipf("cannot make the sample: %v: %s", err, out)
	}
	start, err := KeyframeBefore(t.Context(), ffmpeg, media, 6)
	if err != nil || start < 3.9 || start > 4.2 {
		t.Fatalf("keyframe %v, %v; want about 4", start, err)
	}

	tt := []struct {
		name               string
		opts               *TranscodeOptions
		format             string
		video, audio       string
		channels, bitDepth int
		subtitles          int
		duration           float64
	}{
		{name: "audio only", opts: &TranscodeOptions{Conversion: Conversion{CopyVideo: true, Surround: true}},
			format: "mpegts", video: "hevc", audio: "ac3", channels: 6, bitDepth: 10, duration: 10},
		{name: "audio only seek", opts: &TranscodeOptions{SeekSeconds: 6, Conversion: Conversion{CopyVideo: true, Start: start}},
			format: "mpegts", video: "hevc", audio: "aac", channels: 2, bitDepth: 10, duration: 6},
		{name: "torrent subtitles", opts: &TranscodeOptions{SeekSeconds: 6, TorrentSource: stubTorrent{}, Conversion: Conversion{CopyVideo: true, Surround: true, Start: start}},
			format: "matroska", video: "hevc", audio: "ac3", channels: 6, bitDepth: 10, subtitles: 1, duration: 6},
		{name: "video only seek", opts: &TranscodeOptions{SeekSeconds: 6, Conversion: Conversion{CopyAudio: true}},
			format: "mpegts", video: "h264", audio: "dts", channels: 6, bitDepth: 8, duration: 4},
		{name: "surround", opts: &TranscodeOptions{Conversion: Conversion{Surround: true}},
			format: "mpegts", video: "h264", audio: "ac3", channels: 6, bitDepth: 8, duration: 10},
	}
	for _, tc := range tt {
		t.Run(tc.name, func(t *testing.T) {
			tc.opts.FFmpegPath = ffmpeg
			out, err := os.Create(filepath.Join(t.TempDir(), "out"))
			if err != nil {
				t.Fatal(err)
			}
			defer out.Close()
			var ff exec.Cmd
			// The wrapper hides the file, as an HTTP response cannot seek.
			if err := ServeDLNATranscodedStream(t.Context(), struct{ io.Writer }{out}, media, &ff, tc.opts); err != nil {
				t.Fatal(err)
			}
			got, err := GetMediaStreamsContext(t.Context(), ffmpeg, out.Name())
			if err != nil {
				t.Fatal(err)
			}
			if got.FormatNames[0] != tc.format || got.Video.Codec != tc.video || got.Video.BitDepth != tc.bitDepth ||
				got.Audio[0].Codec != tc.audio || got.Audio[0].Channels != tc.channels || len(got.Subtitles) != tc.subtitles {
				t.Fatalf("got %v %+v %+v %+v", got.FormatNames, got.Video, got.Audio, got.Subtitles)
			}
			// Matroska written to a pipe has no duration.
			if tc.format == "mpegts" && (got.Duration < tc.duration-0.5 || got.Duration > tc.duration+0.5) {
				t.Fatalf("duration %v, want about %v", got.Duration, tc.duration)
			}
		})
	}
}
