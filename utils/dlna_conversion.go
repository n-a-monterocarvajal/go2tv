package utils

import (
	"bytes"
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"time"
)

// Conversion chooses what a DLNA transcode re-encodes. The zero value is
// H.264 video and stereo AAC audio.
type Conversion struct {
	// CopyVideo sends the original video, so no subtitles can be burned in.
	CopyVideo bool
	CopyAudio bool
	// Surround encodes AC-3, up to 5.1, instead of stereo AAC.
	Surround bool
	// Start is where a seeked CopyVideo stream begins: a keyframe, in seconds.
	Start float64
}

// Codecs both MPEG-TS and DLNA renderers commonly take.
var (
	dlnaCopyVideoCodecs = []string{"h264", "hevc", "mpeg2video"}
	dlnaCopyAudioCodecs = []string{"aac", "ac3", "eac3", "dts", "mp2", "mp3"}
)

// For drops the copies MPEG-TS cannot carry; those streams are converted.
func (c Conversion) For(streams *MediaStreams) Conversion {
	c.CopyVideo = c.CopyVideo && streams.Video != nil && slices.Contains(dlnaCopyVideoCodecs, streams.Video.Codec)
	c.CopyAudio = c.CopyAudio && !slices.ContainsFunc(streams.Audio, func(a AudioStream) bool {
		return !slices.Contains(dlnaCopyAudioCodecs, a.Codec)
	})
	return c
}

func (c Conversion) audioArgs() []string {
	switch {
	case c.CopyAudio:
		// Copied packets from before the seek point would precede the video.
		return []string{"-acodec", "copy", "-copypriorss:a", "0"}
	case c.Surround:
		// No -ac: FFmpeg reduces 7.1 to 5.1 and leaves stereo alone.
		return []string{"-acodec", "ac3", "-b:a", "640k"}
	default:
		return []string{"-acodec", "aac", "-ac", "2"}
	}
}

// copiedVideoArgs repackages the video and converts only the audio.
func copiedVideoArgs(in string, opts *TranscodeOptions) []string {
	args := []string{opts.FFmpegPath}
	if in != "pipe:0" && opts.Conversion.Start > 0 {
		// FFmpeg seeks up to 3/23 s before -ss when there are B-frames, which
		// would miss the keyframe. Audio starts there too, not at -ss.
		args = append(args, "-noaccurate_seek", "-ss", strconv.FormatFloat(opts.Conversion.Start+0.2, 'f', 3, 64))
	}
	args = append(args, "-i", in)
	// Matroska could carry text subtitles too, but a 2022 Samsung drops a live
	// one after six seconds.
	args = append(append(args, selectedStreamMaps(opts.AudioTrack)...), "-sn", "-vcodec", "copy")
	// Without -max_delay 0 MPEG-TS starts at 1.4 s, and a renderer may time the
	// subtitle file from there.
	return append(append(args, opts.Conversion.audioArgs()...), "-max_delay", "0", "-f", "mpegts", "pipe:1")
}

// KeyframeBefore returns the position of the last video keyframe at or before
// seconds, where a copied video can start.
func KeyframeBefore(ctx context.Context, ffmpegPath, path string, seconds int) (float64, error) {
	in, err := mediaInput(path)
	if err != nil {
		return 0, fmt.Errorf("KeyframeBefore: %w", err)
	}
	ffprobePath, err := ResolveFFprobePath(ffmpegPath)
	if err != nil {
		return 0, fmt.Errorf("KeyframeBefore: %w", err)
	}
	ctx, cancel := context.WithTimeout(ctx, mediaProbeTimeout)
	defer cancel()
	cmd := exec.CommandContext(ctx, ffprobePath, "-v", "error", "-select_streams", "V:0",
		"-read_intervals", strconv.Itoa(seconds)+"%+#1",
		"-show_entries", "packet=pts_time:format=start_time", "-of", "default=nw=1", in)
	setSysProcAttr(cmd)
	cmd.WaitDelay = time.Second
	output, err := cmd.Output()
	if err != nil {
		return 0, fmt.Errorf("KeyframeBefore: %w", err)
	}
	return parseKeyframe(string(output))
}

func parseKeyframe(output string) (float64, error) {
	values := map[string]float64{}
	for line := range strings.Lines(output) {
		key, value, _ := strings.Cut(strings.TrimSpace(line), "=")
		if v, err := strconv.ParseFloat(value, 64); err == nil {
			values[key] = v
		}
	}
	keyframe, ok := values["pts_time"]
	if !ok {
		return 0, fmt.Errorf("no keyframe in %q", output)
	}
	return max(keyframe-values["start_time"], 0), nil
}

const convertedFilePattern = "go2tv-converted-*.mkv"

// ConvertFile writes a copy of the media at path with its video untouched and
// its audio converted to a temporary Matroska file, for the caller to remove.
// Unlike a live stream, renderers can seek it. It leaves out the subtitles.
// progress gets the seconds of media done so far.
func ConvertFile(ctx context.Context, ffmpegPath, path string, audioTrack int, conversion Conversion, progress func(seconds float64)) (string, error) {
	in, err := mediaInput(path)
	if err != nil {
		return "", fmt.Errorf("ConvertFile: %w", err)
	}
	removeStaleConversions()
	out, err := os.CreateTemp("", convertedFilePattern)
	if err != nil {
		return "", fmt.Errorf("ConvertFile: %w", err)
	}
	_ = out.Close()
	args := append([]string{ffmpegPath, "-y", "-nostats", "-progress", "pipe:1", "-i", in}, selectedStreamMaps(audioTrack)...)
	args = append(append(args, "-sn", "-dn", "-vcodec", "copy"), conversion.audioArgs()...)
	args = append(args, "-f", "matroska", out.Name())
	if err := runFFmpegProcess(ctx, &exec.Cmd{}, nil, in, "", &progressWriter{report: progress}, args, nil); err != nil {
		_ = os.Remove(out.Name())
		return "", fmt.Errorf("ConvertFile: %w", err)
	}
	return out.Name(), nil
}

// removeStaleConversions deletes what a crash left behind: these files are as
// large as a movie. Recent ones may belong to another running Go2TV.
func removeStaleConversions() {
	files, _ := filepath.Glob(filepath.Join(os.TempDir(), convertedFilePattern))
	for _, file := range files {
		if info, err := os.Stat(file); err == nil && time.Since(info.ModTime()) > 48*time.Hour {
			_ = os.Remove(file)
		}
	}
}

// progressWriter reads the output of FFmpeg's -progress.
type progressWriter struct {
	line   []byte
	report func(seconds float64)
}

func (w *progressWriter) Write(p []byte) (int, error) {
	w.line = append(w.line, p...)
	for {
		line, rest, found := bytes.Cut(w.line, []byte("\n"))
		if !found {
			return len(p), nil
		}
		w.line = rest
		if value, ok := bytes.CutPrefix(line, []byte("out_time_us=")); ok {
			if us, err := strconv.ParseFloat(strings.TrimSpace(string(value)), 64); err == nil && us >= 0 {
				w.report(us / 1e6)
			}
		}
	}
}
