package lipsync

import (
	"fmt"
	"strconv"
)

// DecodeArgs returns the ffmpeg arguments that decode any audio or video file to
// raw mono s16le at Rate on stdout, for Align.
func DecodeArgs(path string) []string {
	return []string{
		"-nostdin", "-v", "error",
		"-i", path,
		"-vn", "-ac", "1", "-ar", strconv.Itoa(Rate),
		"-f", "s16le", "-",
	}
}

// audioFilter places the original line so it lands where the model's own track
// did: an original that must start later is delayed, one that must start
// earlier loses its head, and apad lets -t bound the result to the clip length.
func audioFilter(offsetMS int) string {
	switch {
	case offsetMS > 0:
		return fmt.Sprintf("adelay=%d:all=1,apad", offsetMS)
	case offsetMS < 0:
		return fmt.Sprintf("atrim=start=%.3f,asetpts=PTS-STARTPTS,apad", float64(-offsetMS)/1000)
	}
	return "apad"
}

// KeepAudioArgs returns the ffmpeg arguments that copy clipPath's video stream,
// replace its audio with audioPath (AAC) shifted by offsetMS, and cut the result
// to clipSeconds (the original is padded with silence or trimmed to fit).
func KeepAudioArgs(clipPath, audioPath, outPath string, offsetMS int, clipSeconds float64) []string {
	return []string{
		"-nostdin", "-y", "-loglevel", "error",
		"-i", clipPath,
		"-i", audioPath,
		"-map", "0:v:0", "-map", "1:a:0",
		"-c:v", "copy",
		"-af", audioFilter(offsetMS),
		"-c:a", "aac", "-b:a", "192k",
		"-t", strconv.FormatFloat(clipSeconds, 'f', 3, 64),
		"-movflags", "+faststart",
		outPath,
	}
}
