package utils

import (
	"context"
	"fmt"
	"os/exec"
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

// KeepsSubtitles reports a stream that carries the subtitles of a torrent.
// They cannot be served as a file, which needs the whole download.
func (t *TranscodeOptions) KeepsSubtitles() bool {
	return t.Conversion.CopyVideo && t.TorrentSource != nil && t.SubsPath == ""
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
	format := "mpegts"
	if opts.KeepsSubtitles() {
		// MPEG-TS has no text subtitles.
		format = "matroska"
		args = append(args, "-map", "0:V:0", "-map", audioStreamMap(opts.AudioTrack), "-map", "0:s?", "-c:s", "copy")
	} else {
		args = append(append(args, selectedStreamMaps(opts.AudioTrack)...), "-sn")
	}
	args = append(append(args, "-vcodec", "copy"), opts.Conversion.audioArgs()...)
	return append(args, "-f", format, "pipe:1")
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
