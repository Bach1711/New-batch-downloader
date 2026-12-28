package main

import (
	"encoding/json"
	"fmt"
	"math"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"testing"
)

// TestShortsEditorEndToEnd verifies scanning, special filenames, silent clip handling,
// 1.1x speed accuracy, A/V sync (<50ms drift), and merge_history.json deduplication.
func TestShortsEditorEndToEnd(t *testing.T) {
	ed := NewVideoEditor()
	ed.detectCapabilities()
	if ed.cachedFFmpeg == "" {
		t.Skip("ffmpeg not found")
	}

	tmpDir := t.TempDir()
	srcDir := filepath.Join(tmpDir, "5.サッカーの時間です", "Video gốc")
	nestedDir := filepath.Join(srcDir, "sub_#1")
	outDir := filepath.Join(tmpDir, "5.サッカーの時間です", "Video ghép")
	if err := os.MkdirAll(nestedDir, 0755); err != nil {
		t.Fatal(err)
	}

	// Create 6 synthetic short clips: mixed resolutions, Japanese/Vietnamese/special chars, 1 clip without audio.
	clipSpecs := []struct {
		rel      string
		size     string
		fps      string
		dur      string
		hasAudio bool
	}{
		{"clip_01_サッカー.mp4", "720x1280", "30", "12", true},
		{"clip_02_tiếng_việt.mp4", "1080x1920", "25", "13", true},
		{"clip_03_#hash＂quote.mp4", "640x480", "30", "14", false}, // no audio stream!
		{filepath.Join("sub_#1", "clip_04_nested.mp4"), "720x1280", "29.97", "12", true},
		{filepath.Join("sub_#1", "clip_05_大谷翔平.mp4"), "1080x1920", "30", "13", true},
		{"clip_06_extra.mp4", "720x1280", "30", "11", true},
	}

	for _, cs := range clipSpecs {
		full := filepath.Join(srcDir, cs.rel)
		args := []string{
			"-hide_banner", "-y", "-v", "error",
			"-f", "lavfi", "-i", fmt.Sprintf("testsrc=size=%s:rate=%s:duration=%s", cs.size, cs.fps, cs.dur),
		}
		if cs.hasAudio {
			args = append(args,
				"-f", "lavfi", "-i", fmt.Sprintf("sine=frequency=440:sample_rate=44100:duration=%s", cs.dur),
				"-c:v", "libx264", "-preset", "ultrafast", "-pix_fmt", "yuv420p",
				"-c:a", "aac", "-shortest", full,
			)
		} else {
			args = append(args,
				"-c:v", "libx264", "-preset", "ultrafast", "-pix_fmt", "yuv420p",
				full,
			)
		}
		cmd := exec.Command(ed.cachedFFmpeg, args...)
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("failed to generate test clip %s: %v (%s)", cs.rel, err, string(out))
		}
	}

	// Create ignored junk files.
	_ = os.WriteFile(filepath.Join(srcDir, "broken.mp4.part"), []byte("partial"), 0644)
	_ = os.WriteFile(filepath.Join(srcDir, "notes.txt"), []byte("hello"), 0644)
	_ = os.WriteFile(filepath.Join(srcDir, "list.csv"), []byte("a,b"), 0644)
	_ = os.WriteFile(filepath.Join(srcDir, "empty.mp4"), []byte{}, 0644)

	// 1. Verify ScanChannelFolder
	info, err := ed.ScanChannelFolder(srcDir, outDir, 5)
	if err != nil {
		t.Fatalf("ScanChannelFolder failed: %v", err)
	}
	if info.Name != "5.サッカーの時間です" {
		t.Errorf("expected derived channel name '5.サッカーの時間です', got %q", info.Name)
	}
	if info.TotalClips != 6 || info.RemainingClips != 6 || info.UsedClips != 0 {
		t.Fatalf("unexpected scan counts: %+v", info)
	}

	// 2. Run processChannel with default settings (minClips=5, minDuration=60s, speed=1.1x)
	settings := normalizeSettings(ShortsMergeSettings{
		Speed:          1.1,
		MinClips:       5,
		MinDurationSec: 60,
		Resolution:     "1080x1920",
		MergeRemainder: true,
	})
	completed, newOutputs, errs := ed.processChannel(ShortsChannelTask{
		ID:     "test-1",
		Name:   info.Name,
		SrcDir: srcDir,
		OutDir: outDir,
	}, settings)

	if !completed || errs != 0 || newOutputs != 1 {
		t.Fatalf("unexpected processChannel result: completed=%v newOutputs=%d errs=%d", completed, newOutputs, errs)
	}

	// 3. Verify merge_history.json & zero duplicate clips
	hist := loadMergeHistory(outDir)
	if len(hist.Outputs) != 1 {
		t.Fatalf("expected 1 output record in merge_history.json, got %d", len(hist.Outputs))
	}
	rec := hist.Outputs[0]
	if rec.SourceDurationSec < 60 {
		t.Errorf("expected source duration >= 60s, got %.2fs", rec.SourceDurationSec)
	}
	seen := map[string]bool{}
	for _, c := range hist.UsedClips {
		if seen[c] {
			t.Fatalf("duplicate clip detected in history: %s", c)
		}
		seen[c] = true
	}

	// 4. Verify output video properties & A/V sync (< 50ms drift) via ffprobe
	outVideo := filepath.Join(outDir, rec.FileName)
	if ed.cachedFFprobe != "" {
		cmd := exec.Command(ed.cachedFFprobe,
			"-v", "error",
			"-show_entries", "stream=codec_type,width,height,duration:format=duration",
			"-of", "json",
			outVideo,
		)
		raw, err := cmd.Output()
		if err != nil {
			t.Fatalf("ffprobe on output failed: %v", err)
		}
		var probe struct {
			Streams []struct {
				CodecType string `json:"codec_type"`
				Width     int    `json:"width"`
				Height    int    `json:"height"`
				Duration  string `json:"duration"`
			} `json:"streams"`
			Format struct {
				Duration string `json:"duration"`
			} `json:"format"`
		}
		if err := json.Unmarshal(raw, &probe); err != nil {
			t.Fatalf("unmarshal ffprobe output: %v", err)
		}

		var vDur, aDur float64
		var w, h int
		for _, s := range probe.Streams {
			if s.CodecType == "video" {
				w, h = s.Width, s.Height
				vDur, _ = strconv.ParseFloat(s.Duration, 64)
			}
			if s.CodecType == "audio" {
				aDur, _ = strconv.ParseFloat(s.Duration, 64)
			}
		}
		if w != 1080 || h != 1920 {
			t.Errorf("expected 1080x1920 output, got %dx%d", w, h)
		}
		driftMs := math.Abs(vDur-aDur) * 1000
		t.Logf("Output %s: %dx%d, srcDur=%.2fs, vDur=%.3fs, aDur=%.3fs, A/V drift=%.1fms, encoder=%s",
			rec.FileName, w, h, rec.SourceDurationSec, vDur, aDur, driftMs, rec.Encoder)
		if driftMs > 50 {
			t.Errorf("A/V drift %.1fms exceeds 50ms threshold", driftMs)
		}
		expectedDur := rec.SourceDurationSec / 1.1
		if math.Abs(vDur-expectedDur) > 0.5 {
			t.Errorf("expected output duration ~%.2fs (1.1x), got %.2fs", expectedDur, vDur)
		}
	}

	// 5. Re-scan after merge: verify history is respected (usedClips updated, remainingClips decreased)
	info2, err := ed.ScanChannelFolder(srcDir, outDir, 5)
	if err != nil {
		t.Fatalf("second ScanChannelFolder failed: %v", err)
	}
	if info2.UsedClips != len(rec.Clips) || info2.DoneOutputs != 1 {
		t.Errorf("expected usedClips=%d doneOutputs=1 after rescan, got %+v", len(rec.Clips), info2)
	}
}

func TestShortsEditorConcurrencyAndSessionHelper(t *testing.T) {
	if got := gpuTimeoutForConcurrency(1).Seconds(); got != 150 {
		t.Errorf("expected 150s for 1 thread, got %.0fs", got)
	}
	if got := gpuTimeoutForConcurrency(2).Seconds(); got != 240 {
		t.Errorf("expected 240s for 2 threads, got %.0fs", got)
	}
	if got := gpuTimeoutForConcurrency(3).Seconds(); got != 300 {
		t.Errorf("expected 300s for 3 threads, got %.0fs", got)
	}
	if got := gpuTimeoutForConcurrency(4).Seconds(); got != 360 {
		t.Errorf("expected 360s for 4 threads, got %.0fs", got)
	}

	ed := NewVideoEditor()
	ed.detectCapabilities()
	if ed.cachedFFmpeg == "" {
		t.Skip("ffmpeg not found")
	}

	tmpDir := t.TempDir()
	// Verify SetActiveSessionDirectory creates directory and resets globalSession cleanly
	sessDir := filepath.Join(tmpDir, "session_ch2")
	globalSession.isActive = true
	globalSession.filePath = "dummy.csv"
	if err := ed.SetActiveSessionDirectory(sessDir, true); err != nil {
		t.Fatalf("SetActiveSessionDirectory failed: %v", err)
	}
	if userSelectedSessionDir != sessDir {
		t.Errorf("expected userSelectedSessionDir=%q, got %q", sessDir, userSelectedSessionDir)
	}
	if globalSession.isActive {
		t.Errorf("expected globalSession.isActive to be reset to false")
	}

	// Build 2 independent channels and merge them concurrently with Concurrency=2
	tasks := make([]ShortsChannelTask, 0, 2)
	for ch := 1; ch <= 2; ch++ {
		srcDir := filepath.Join(tmpDir, fmt.Sprintf("channel_%d", ch), "src")
		outDir := filepath.Join(tmpDir, fmt.Sprintf("channel_%d", ch), "out")
		if err := os.MkdirAll(srcDir, 0755); err != nil {
			t.Fatal(err)
		}
		for i := 1; i <= 5; i++ {
			clip := filepath.Join(srcDir, fmt.Sprintf("clip_%d.mp4", i))
			cmd := exec.Command(ed.cachedFFmpeg,
				"-hide_banner", "-y", "-v", "error",
				"-f", "lavfi", "-i", "testsrc=size=360x640:rate=30:duration=13",
				"-f", "lavfi", "-i", "sine=frequency=440:sample_rate=44100:duration=13",
				"-c:v", "libx264", "-preset", "ultrafast", "-pix_fmt", "yuv420p",
				"-c:a", "aac", "-shortest", clip,
			)
			if out, err := cmd.CombinedOutput(); err != nil {
				t.Fatalf("gen clip ch%d-%d failed: %v (%s)", ch, i, err, string(out))
			}
		}
		tasks = append(tasks, ShortsChannelTask{
			ID:     fmt.Sprintf("ch-%d", ch),
			Name:   fmt.Sprintf("Channel %d", ch),
			SrcDir: srcDir,
			OutDir: outDir,
		})
	}

	settings := normalizeSettings(ShortsMergeSettings{
		Speed:          1.1,
		MinClips:       5,
		MinDurationSec: 60,
		Resolution:     "1080x1920",
		MergeRemainder: true,
		Concurrency:    2,
	})
	ed.runQueue(tasks, settings)

	for _, task := range tasks {
		hist := loadMergeHistory(task.OutDir)
		if len(hist.Outputs) != 1 {
			t.Fatalf("channel %s: expected 1 merged output, got %d", task.Name, len(hist.Outputs))
		}
		outFile := filepath.Join(task.OutDir, hist.Outputs[0].FileName)
		if st, err := os.Stat(outFile); err != nil || st.Size() < 1024 {
			t.Fatalf("channel %s: invalid output file %s: %v", task.Name, outFile, err)
		}
	}
}
