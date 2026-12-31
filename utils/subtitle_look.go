package utils

import (
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
)

// SubtitleEffect separates burned-in plain text from the picture.
type SubtitleEffect int

const (
	SubtitleEffectOutline SubtitleEffect = iota
	SubtitleEffectShadow                 // drop shadow with a thin outline
	SubtitleEffectBox                    // translucent dark box
	SubtitleEffectNone
)

// SubtitleColor is the text color of burned-in plain text subtitles.
type SubtitleColor int

const (
	SubtitleColorWhite SubtitleColor = iota
	SubtitleColorYellow
)

// SubtitlePosition is the distance of burned-in plain text from the bottom.
type SubtitlePosition int

const (
	SubtitlePositionBottom SubtitlePosition = iota
	SubtitlePositionRaised
	SubtitlePositionHigh
)

const (
	minSubtitleScale = 25
	maxSubtitleScale = 400
)

// SubtitleLook adjusts burned-in subtitles. The zero value changes nothing.
type SubtitleLook struct {
	// Scale is a percentage of the normal size; 0 means 100. It also applies to
	// the styles of ASS/SSA scripts, but not to bitmap subtitles.
	Scale int
	// The rest applies to plain text only: ASS/SSA scripts bring their own.
	Effect   SubtitleEffect
	Color    SubtitleColor
	Position SubtitlePosition
}

func (l SubtitleLook) scale() float64 {
	if l.Scale == 0 {
		return 1
	}
	return float64(min(max(l.Scale, minSubtitleScale), maxSubtitleScale)) / 100
}

// scaleASSFile returns a copy of an ASS/SSA file with its styles scaled, which
// the caller removes, or path itself when there is nothing to scale.
func scaleASSFile(path string, scale float64) (string, error) {
	if scale == 1 {
		return path, nil
	}
	data, err := os.ReadFile(path)
	if err != nil {
		return path, fmt.Errorf("scaleASSFile: %w", err)
	}
	file, err := os.CreateTemp("", "go2tv-sub-*"+filepath.Ext(path))
	if err != nil {
		return path, fmt.Errorf("scaleASSFile: %w", err)
	}
	_, err = file.WriteString(scaleASSStyles(string(data), scale))
	if closeErr := file.Close(); err == nil {
		err = closeErr
	}
	if err != nil {
		_ = os.Remove(file.Name())
		return path, fmt.Errorf("scaleASSFile: %w", err)
	}
	return file.Name(), nil
}

// scaleASSStyles scales the text of a script's styles. Sizes set inside events
// (\fs), typical of positioned signs, stay as authored.
func scaleASSStyles(script string, scale float64) string {
	if scale == 1 {
		return script
	}
	scaled := []string{"fontsize", "outline", "shadow", "spacing"}
	var format []string
	inStyles := false
	lines := strings.SplitAfter(script, "\n")
	for i, line := range lines {
		trimmed := strings.TrimSpace(strings.TrimPrefix(line, "\ufeff"))
		if strings.HasPrefix(trimmed, "[") {
			section := strings.ToLower(trimmed)
			inStyles = section == "[v4+ styles]" || section == "[v4 styles]"
			continue
		}
		key, value, ok := strings.Cut(trimmed, ":")
		if !inStyles || !ok {
			continue
		}
		switch strings.ToLower(strings.TrimSpace(key)) {
		case "format":
			format = strings.Split(strings.ToLower(value), ",")
			for j := range format {
				format[j] = strings.TrimSpace(format[j])
			}
		case "style":
			fields := strings.Split(value, ",")
			for j := range min(len(fields), len(format)) {
				if !slices.Contains(scaled, format[j]) {
					continue
				}
				if number, err := strconv.ParseFloat(strings.TrimSpace(fields[j]), 64); err == nil {
					fields[j] = strconv.FormatFloat(number*scale, 'f', -1, 64)
				}
			}
			ending := line[len(strings.TrimRight(line, "\r\n")):]
			lines[i] = "Style:" + strings.Join(fields, ",") + ending
		}
	}
	return strings.Join(lines, "")
}
