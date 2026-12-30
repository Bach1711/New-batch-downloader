package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"math/rand"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"time"

	wailsruntime "github.com/wailsapp/wails/v2/pkg/runtime"
)

const (
	mergeHistoryFilename = "merge_history.json"
	gpuEncodeTimeout     = 150 * time.Second
	cpuEncodeTimeout     = 420 * time.Second
	probeClipTimeout     = 20 * time.Second
)

// VideoEditor handles batch Shorts merging independently from the video downloader.
type VideoEditor struct {
	ctx           context.Context
	mu            sync.Mutex
	running       bool
	stopRequested atomic.Bool

	dirLocksMu sync.Mutex
	dirLocks   map[string]*sync.Mutex

	detectOnce      sync.Once
	cachedFFmpeg    string
	cachedFFprobe   string
	cachedEncoder   string
	cachedEncErrStr string
}

// ShortsMergeSettings configures how clips are merged.
type ShortsMergeSettings struct {
	Speed          float64 `json:"speed"`
	MinClips       int     `json:"minClips"`
	MinDurationSec float64 `json:"minDurationSec"`
	Resolution     string  `json:"resolution"`
	MergeRemainder bool    `json:"mergeRemainder"`
	Concurrency    int     `json:"concurrency"`
}

// ShortsChannelInfo represents scanned channel metadata returned to the frontend.
type ShortsChannelInfo struct {
	Name           string `json:"name"`
	SrcDir         string `json:"srcDir"`
	OutDir         string `json:"outDir"`
	TotalClips     int    `json:"totalClips"`
	UsedClips      int    `json:"usedClips"`
	RemainingClips int    `json:"remainingClips"`
	DoneOutputs    int    `json:"doneOutputs"`
	EstOutputs     int    `json:"estOutputs"`
	Status         string `json:"status"` // "queued" | "done" | "empty"
}

// ShortsChannelTask is an item queued by the frontend for merging.
type ShortsChannelTask struct {
	ID     string `json:"id"`
	Name   string `json:"name"`
	SrcDir string `json:"srcDir"`
	OutDir string `json:"outDir"`
}

// ShortsSystemInfo exposes detected ffmpeg/ffprobe/GPU capabilities to the UI.
type ShortsSystemInfo struct {
	FFmpegPath  string `json:"ffmpegPath"`
	FFprobePath string `json:"ffprobePath"`
	Encoder     string `json:"encoder"`
	EncoderName string `json:"encoderName"`
	Ready       bool   `json:"ready"`
	Error       string `json:"error"`
}

// ShortsOutputRecord logs a single merged output file inside merge_history.json.
type ShortsOutputRecord struct {
	FileName          string   `json:"fileName"`
	Clips             []string `json:"clips"`
	SourceDurationSec float64  `json:"sourceDurationSec"`
	OutputDurationSec float64  `json:"outputDurationSec"`
	Speed             float64  `json:"speed"`
	Encoder           string   `json:"encoder"`
	CreatedAt         string   `json:"createdAt"`
}

// ShortsMergeHistory persists merged clips per channel to prevent duplicates and allow resume.
type ShortsMergeHistory struct {
	ChannelName string               `json:"channelName"`
	SrcDir      string               `json:"srcDir"`
	OutDir      string               `json:"outDir"`
	UsedClips   []string             `json:"usedClips"`
	Outputs     []ShortsOutputRecord `json:"outputs"`
	UpdatedAt   string               `json:"updatedAt"`
}

type shortsClipMeta struct {
	AbsPath  string
	RelPath  string
	Duration float64
	HasAudio bool
	HasVideo bool
}

type ffprobeJSON struct {
	Streams []struct {
		CodecType string `json:"codec_type"`
		Duration  string `json:"duration"`
	} `json:"streams"`
	Format struct {
		Duration string `json:"duration"`
	} `json:"format"`
}

var (
	reFFmpegDuration = regexp.MustCompile(`Duration:\s*(\d+):(\d+):(\d+(?:\.\d+)?)`)
	reFFmpegAudio    = regexp.MustCompile(`Stream\s+#\d+:\d+.*:\s*Audio:`)
	reFFmpegVideo    = regexp.MustCompile(`Stream\s+#\d+:\d+.*:\s*Video:`)
	reOutputIndex    = regexp.MustCompile(`^video_ghep_(\d+)\.mp4$`)

	cookiesFileMu   sync.RWMutex
	userCookiesFile string
)

func getActiveCookiesFile() string {
	cookiesFileMu.RLock()
	p := userCookiesFile
	cookiesFileMu.RUnlock()
	if p == "" {
		return ""
	}
	if st, err := os.Stat(p); err == nil && !st.IsDir() && st.Size() > 0 {
		return p
	}
	return ""
}

// SelectCookiesFile opens a native Windows file dialog to pick an optional cookies.txt file
// for yt-dlp authentication (helps prevent YouTube anti-bot sign-in errors during heavy batch runs).
func (e *VideoEditor) SelectCookiesFile() (string, error) {
	if e.ctx == nil {
		return "", errors.New("application context not initialized")
	}
	filePath, err := wailsruntime.OpenFileDialog(e.ctx, wailsruntime.OpenDialogOptions{
		Title: "Chọn file cookies.txt cho yt-dlp (tùy chọn)",
		Filters: []wailsruntime.FileFilter{
			{DisplayName: "Cookies Text Files (*.txt)", Pattern: "*.txt"},
			{DisplayName: "All Files (*.*)", Pattern: "*.*"},
		},
	})
	if err != nil {
		return "", err
	}
	if strings.TrimSpace(filePath) == "" {
		return "", nil
	}
	clean := filepath.Clean(filePath)
	cookiesFileMu.Lock()
	userCookiesFile = clean
	cookiesFileMu.Unlock()
	return clean, nil
}

// ClearCookiesFile clears the currently selected cookies.txt path.
func (e *VideoEditor) ClearCookiesFile() {
	cookiesFileMu.Lock()
	userCookiesFile = ""
	cookiesFileMu.Unlock()
}

// GetCookiesFile returns the currently configured cookies.txt path, if any.
func (e *VideoEditor) GetCookiesFile() string {
	return getActiveCookiesFile()
}

// NewVideoEditor creates a new VideoEditor instance.
func NewVideoEditor() *VideoEditor {
	return &VideoEditor{
		dirLocks: make(map[string]*sync.Mutex),
	}
}

// SetActiveSessionDirectory updates the active Session directory for per-channel downloads
// without modifying app.go. When resetActive is true, the next InitSessionCSVWrapper call
// creates a fresh session CSV inside dir instead of reusing a previous channel's session file.
func (e *VideoEditor) SetActiveSessionDirectory(dir string, resetActive bool) error {
	trimmed := strings.TrimSpace(dir)
	if trimmed == "" {
		userSelectedSessionDir = ""
		return nil
	}
	clean := filepath.Clean(trimmed)
	if err := os.MkdirAll(clean, 0755); err != nil {
		return fmt.Errorf("không thể tạo thư mục Session %s: %w", clean, err)
	}
	userSelectedSessionDir = clean
	if resetActive {
		sessionFileMutex.Lock()
		if globalSession != nil {
			globalSession.isActive = false
			globalSession.filePath = ""
		}
		sessionFileMutex.Unlock()
	}
	return nil
}

func (e *VideoEditor) startup(ctx context.Context) {
	e.ctx = ctx
	go e.detectCapabilities()
}

// SelectFolder opens the native Windows folder picker dialog.
func (e *VideoEditor) SelectFolder(title string) (string, error) {
	if e.ctx == nil {
		return "", errors.New("application context not initialized")
	}
	if strings.TrimSpace(title) == "" {
		title = "Chọn thư mục"
	}
	dir, err := wailsruntime.OpenDirectoryDialog(e.ctx, wailsruntime.OpenDialogOptions{
		Title: title,
	})
	if err != nil {
		return "", err
	}
	return dir, nil
}

// SelectAndReadLinkFile opens a native Windows file dialog (avoiding WebView2's HTML <input type="file">)
// and returns the text contents of the selected link / failed-downloads file.
func (e *VideoEditor) SelectAndReadLinkFile() (string, error) {
	if e.ctx == nil {
		return "", errors.New("application context not initialized")
	}
	filePath, err := wailsruntime.OpenFileDialog(e.ctx, wailsruntime.OpenDialogOptions{
		Title: "Chọn file danh sách link (.txt, failed_downloads...)",
		Filters: []wailsruntime.FileFilter{
			{DisplayName: "Link Files (*.txt, *.url, *.m3u, *.m3u8)", Pattern: "*.txt;*.url;*.m3u;*.m3u8"},
			{DisplayName: "All Files (*.*)", Pattern: "*.*"},
		},
	})
	if err != nil {
		return "", err
	}
	if strings.TrimSpace(filePath) == "" {
		return "", nil
	}
	data, err := os.ReadFile(filePath)
	if err != nil {
		return "", fmt.Errorf("không thể đọc file %s: %w", filePath, err)
	}
	// Strip UTF-8 BOM if present
	content := strings.TrimPrefix(string(data), "\xef\xbb\xbf")
	return content, nil
}

// OpenFolderInExplorer opens the specified folder in Windows Explorer.
func (e *VideoEditor) OpenFolderInExplorer(path string) error {
	clean := filepath.Clean(strings.TrimSpace(path))
	if clean == "" || clean == "." {
		return errors.New("đường dẫn thư mục không hợp lệ")
	}
	if _, err := os.Stat(clean); os.IsNotExist(err) {
		if mkErr := os.MkdirAll(clean, 0755); mkErr != nil {
			return fmt.Errorf("không thể mở thư mục: %w", mkErr)
		}
	}
	cmd := exec.Command("explorer.exe", clean)
	return cmd.Start()
}

// GetSystemInfo returns detected FFmpeg, FFprobe, and GPU encoder information.
func (e *VideoEditor) GetSystemInfo() ShortsSystemInfo {
	e.detectCapabilities()
	return ShortsSystemInfo{
		FFmpegPath:  e.cachedFFmpeg,
		FFprobePath: e.cachedFFprobe,
		Encoder:     e.cachedEncoder,
		EncoderName: encoderDisplayName(e.cachedEncoder),
		Ready:       e.cachedFFmpeg != "",
		Error:       e.cachedEncErrStr,
	}
}

// IsMergeRunning reports whether a batch merge job is currently running.
func (e *VideoEditor) IsMergeRunning() bool {
	e.mu.Lock()
	defer e.mu.Unlock()
	return e.running
}

// ScanChannelFolder recursively scans srcDir for valid .mp4 files and reads merge_history.json.
func (e *VideoEditor) ScanChannelFolder(srcDir string, outDir string, minClips int) (ShortsChannelInfo, error) {
	srcClean := filepath.Clean(strings.TrimSpace(srcDir))
	outClean := filepath.Clean(strings.TrimSpace(outDir))
	if srcClean == "" || srcClean == "." {
		return ShortsChannelInfo{}, errors.New("thư mục nguồn không hợp lệ")
	}
	st, err := os.Stat(srcClean)
	if err != nil {
		return ShortsChannelInfo{}, fmt.Errorf("không tìm thấy thư mục nguồn: %w", err)
	}
	if !st.IsDir() {
		return ShortsChannelInfo{}, errors.New("đường dẫn nguồn không phải là thư mục")
	}
	if minClips < 2 {
		minClips = 5
	}

	clips, err := collectValidMP4s(srcClean, outClean)
	if err != nil {
		return ShortsChannelInfo{}, err
	}

	history := loadMergeHistory(outClean)
	usedSet := buildUsedSet(history)

	usedCount := 0
	for _, rel := range clips {
		if isClipUsed(rel, usedSet) {
			usedCount++
		}
	}

	totalClips := len(clips)
	remaining := totalClips - usedCount
	if remaining < 0 {
		remaining = 0
	}
	doneOutputs := len(history.Outputs)

	estRemaining := 0
	if remaining >= minClips {
		estRemaining = remaining / minClips
	} else if remaining > 0 {
		// Might still satisfy >= MinDurationSec if MergeRemainder is enabled.
		estRemaining = 1
	}

	estOutputs := doneOutputs + estRemaining
	status := "queued"
	if totalClips == 0 {
		status = "empty"
		estOutputs = doneOutputs
	} else if remaining == 0 {
		status = "done"
		estOutputs = doneOutputs
	}

	return ShortsChannelInfo{
		Name:           deriveChannelName(srcClean, outClean),
		SrcDir:         srcClean,
		OutDir:         outClean,
		TotalClips:     totalClips,
		UsedClips:      usedCount,
		RemainingClips: remaining,
		DoneOutputs:    doneOutputs,
		EstOutputs:     estOutputs,
		Status:         status,
	}, nil
}

// StartMergeQueue starts sequential batch merging across all provided channel tasks.
func (e *VideoEditor) StartMergeQueue(tasks []ShortsChannelTask, settings ShortsMergeSettings) error {
	if len(tasks) == 0 {
		return errors.New("chưa có kênh nào được chọn để ghép")
	}

	e.detectCapabilities()
	if e.cachedFFmpeg == "" {
		return errors.New("không tìm thấy ffmpeg.exe trên máy")
	}

	settings = normalizeSettings(settings)

	e.mu.Lock()
	if e.running {
		e.mu.Unlock()
		return errors.New("đang có tiến trình ghép đang chạy")
	}
	e.running = true
	e.stopRequested.Store(false)
	e.mu.Unlock()

	go e.runQueue(tasks, settings)
	return nil
}

// StopMergeQueue requests a safe stop right after the currently encoding video finishes.
func (e *VideoEditor) StopMergeQueue() error {
	e.mu.Lock()
	running := e.running
	e.mu.Unlock()

	if !running {
		return nil
	}
	if !e.stopRequested.Swap(true) {
		e.emitLog("info", "Đã nhận lệnh dừng — sẽ dừng an toàn ngay sau khi hoàn tất video hiện tại.")
	}
	return nil
}

func (e *VideoEditor) runQueue(tasks []ShortsChannelTask, settings ShortsMergeSettings) {
	defer func() {
		e.mu.Lock()
		e.running = false
		e.mu.Unlock()
	}()

	workers := settings.Concurrency
	if workers < 1 {
		workers = 1
	}
	if workers > len(tasks) {
		workers = len(tasks)
	}

	encName := encoderDisplayName(e.cachedEncoder)
	gpuTimeout := gpuTimeoutForConcurrency(workers)
	e.emitLog("info", fmt.Sprintf(
		"Bắt đầu ghép hàng loạt (%d kênh • %d luồng song song • tối thiểu %d clip & %.0fs gốc • Speed %.2fx • %s • GPU timeout %.0fs • Encoder: %s)",
		len(tasks), workers, settings.MinClips, settings.MinDurationSec, settings.Speed, settings.Resolution, gpuTimeout.Seconds(), encName,
	))

	var totalCompletedChannels atomic.Int64
	var totalNewOutputs atomic.Int64
	var totalErrors atomic.Int64

	jobs := make(chan ShortsChannelTask, len(tasks))
	for _, t := range tasks {
		jobs <- t
	}
	close(jobs)

	var wg sync.WaitGroup
	for w := 0; w < workers; w++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for task := range jobs {
				if e.stopRequested.Load() {
					return
				}
				unlock := e.lockChannelDirs(task.SrcDir, task.OutDir)
				completed, newOutputs, chErrors := e.processChannel(task, settings)
				unlock()

				totalNewOutputs.Add(int64(newOutputs))
				totalErrors.Add(int64(chErrors))
				if completed {
					totalCompletedChannels.Add(1)
				}
			}
		}()
	}
	wg.Wait()

	stopped := e.stopRequested.Load()
	completedCount := int(totalCompletedChannels.Load())
	newOutCount := int(totalNewOutputs.Load())
	errCount := int(totalErrors.Load())

	if stopped {
		e.emitLog("info", fmt.Sprintf("Đã dừng an toàn sau khi xuất %d video mới. Lịch sử merge_history.json đã được lưu.", newOutCount))
	} else {
		e.emitLog("ok", fmt.Sprintf("Hoàn tất toàn bộ hàng đợi: %d/%d kênh xong, xuất mới %d video (%d lỗi).", completedCount, len(tasks), newOutCount, errCount))
	}

	e.emitEvent("editor:queue_done", map[string]interface{}{
		"stopped":           stopped,
		"totalChannels":     len(tasks),
		"completedChannels": completedCount,
		"totalOutputs":      newOutCount,
		"errorCount":        errCount,
	})
}

func (e *VideoEditor) lockChannelDirs(srcDir, outDir string) func() {
	keys := make([]string, 0, 2)
	if s := strings.ToLower(filepath.Clean(strings.TrimSpace(srcDir))); s != "" && s != "." {
		keys = append(keys, "dir:"+s)
	}
	if o := strings.ToLower(filepath.Clean(strings.TrimSpace(outDir))); o != "" && o != "." {
		k := "dir:" + o
		if len(keys) == 0 || keys[0] != k {
			keys = append(keys, k)
		}
	}
	sort.Strings(keys)

	locks := make([]*sync.Mutex, 0, len(keys))
	e.dirLocksMu.Lock()
	if e.dirLocks == nil {
		e.dirLocks = make(map[string]*sync.Mutex)
	}
	for _, k := range keys {
		m, ok := e.dirLocks[k]
		if !ok {
			m = &sync.Mutex{}
			e.dirLocks[k] = m
		}
		locks = append(locks, m)
	}
	e.dirLocksMu.Unlock()

	for _, m := range locks {
		m.Lock()
	}
	return func() {
		for i := len(locks) - 1; i >= 0; i-- {
			locks[i].Unlock()
		}
	}
}

func (e *VideoEditor) processChannel(task ShortsChannelTask, settings ShortsMergeSettings) (bool, int, int) {
	srcDir := filepath.Clean(strings.TrimSpace(task.SrcDir))
	outDir := filepath.Clean(strings.TrimSpace(task.OutDir))
	chName := strings.TrimSpace(task.Name)
	if chName == "" {
		chName = deriveChannelName(srcDir, outDir)
	}

	if err := os.MkdirAll(outDir, 0755); err != nil {
		msg := fmt.Sprintf("[%s] Không thể tạo thư mục xuất %s: %v", chName, outDir, err)
		e.emitLog("error", msg)
		e.emitEvent("editor:channel_done", map[string]interface{}{
			"channelId":    task.ID,
			"channelName":  chName,
			"status":       "queued",
			"errorCount":   1,
			"errorMessage": msg,
		})
		return false, 0, 1
	}

	allRelClips, err := collectValidMP4s(srcDir, outDir)
	if err != nil {
		msg := fmt.Sprintf("[%s] Lỗi quét thư mục nguồn: %v", chName, err)
		e.emitLog("error", msg)
		e.emitEvent("editor:channel_done", map[string]interface{}{
			"channelId":    task.ID,
			"channelName":  chName,
			"status":       "queued",
			"errorCount":   1,
			"errorMessage": msg,
		})
		return false, 0, 1
	}

	history := loadMergeHistory(outDir)
	history.ChannelName = chName
	history.SrcDir = srcDir
	history.OutDir = outDir
	usedSet := buildUsedSet(history)

	unused := make([]string, 0, len(allRelClips))
	usedCount := 0
	for _, rel := range allRelClips {
		if isClipUsed(rel, usedSet) {
			usedCount++
		} else {
			unused = append(unused, rel)
		}
	}

	totalClips := len(allRelClips)
	doneOutputs := len(history.Outputs)

	if totalClips == 0 {
		e.emitLog("warn", fmt.Sprintf("[%s] Không có file .mp4 hợp lệ nào trong thư mục nguồn.", chName))
		e.emitEvent("editor:channel_done", map[string]interface{}{
			"channelId":   task.ID,
			"channelName": chName,
			"status":      "empty",
			"doneOutputs": doneOutputs,
			"estOutputs":  doneOutputs,
			"usedClips":   0,
			"totalClips":  0,
			"errorCount":  0,
		})
		return true, 0, 0
	}

	if len(unused) == 0 {
		e.emitLog("ok", fmt.Sprintf("[%s] Tất cả %d clip đã được ghép trước đó.", chName, totalClips))
		e.emitEvent("editor:channel_done", map[string]interface{}{
			"channelId":   task.ID,
			"channelName": chName,
			"status":      "done",
			"doneOutputs": doneOutputs,
			"estOutputs":  doneOutputs,
			"usedClips":   usedCount,
			"totalClips":  totalClips,
			"errorCount":  0,
		})
		return true, 0, 0
	}

	// Shuffle unused clips for variety while guaranteeing zero duplicates.
	rng := rand.New(rand.NewSource(time.Now().UnixNano()))
	rng.Shuffle(len(unused), func(i, j int) {
		unused[i], unused[j] = unused[j], unused[i]
	})

	nextIndex := findNextOutputIndex(outDir, history)
	poolCursor := 0
	newOutputs := 0
	errorCount := 0
	var totalEncodeDuration float64

	estOutputs := doneOutputs + estimateRemainingOutputs(len(unused), settings.MinClips)
	e.emitLog("info", fmt.Sprintf("=== Bắt đầu kênh [%s]: %d clip chưa ghép (dự kiến ~%d video) ===", chName, len(unused), estOutputs-doneOutputs))

	for poolCursor < len(unused) {
		if e.stopRequested.Load() {
			e.emitEvent("editor:channel_done", map[string]interface{}{
				"channelId":   task.ID,
				"channelName": chName,
				"status":      "queued",
				"doneOutputs": doneOutputs,
				"estOutputs":  estOutputs,
				"usedClips":   usedCount,
				"totalClips":  totalClips,
				"errorCount":  errorCount,
			})
			return false, newOutputs, errorCount
		}

		// Collect next batch lazily: >= MinClips AND total source duration >= MinDurationSec.
		batch := make([]shortsClipMeta, 0, settings.MinClips+2)
		var batchDur float64

		for poolCursor < len(unused) {
			if len(batch) >= settings.MinClips && batchDur >= settings.MinDurationSec {
				break
			}
			rel := unused[poolCursor]
			poolCursor++
			abs := filepath.Join(srcDir, filepath.FromSlash(rel))

			meta, probeErr := e.probeClip(abs, rel)
			if probeErr != nil || !meta.HasVideo || meta.Duration <= 0.1 {
				e.emitLog("warn", fmt.Sprintf("[%s] Bỏ qua clip lỗi/không đọc được: %s (%v)", chName, rel, probeErr))
				continue
			}
			batch = append(batch, meta)
			batchDur += meta.Duration
		}

		if len(batch) == 0 {
			break
		}

		meetsNormal := len(batch) >= settings.MinClips && batchDur >= settings.MinDurationSec
		meetsRemainder := settings.MergeRemainder && batchDur >= settings.MinDurationSec
		if !meetsNormal && !meetsRemainder {
			e.emitLog("info", fmt.Sprintf(
				"[%s] Còn dư %d clip (tổng %.1fs < %.0fs) — giữ nguyên để ghép đợt sau.",
				chName, len(batch), batchDur, settings.MinDurationSec,
			))
			break
		}

		fileName := fmt.Sprintf("video_ghep_%03d.mp4", nextIndex)
		outPath := filepath.Join(outDir, fileName)

		remainingAfterBatch := len(unused) - poolCursor
		estOutputs = doneOutputs + 1 + estimateRemainingOutputs(remainingAfterBatch, settings.MinClips)
		avgSec := 0.0
		if newOutputs > 0 {
			avgSec = totalEncodeDuration / float64(newOutputs)
		}
		etaSec := 0
		if avgSec > 0 {
			etaSec = int(math.Round(avgSec * float64(estOutputs-doneOutputs)))
		}

		e.emitEvent("editor:progress", map[string]interface{}{
			"channelId":      task.ID,
			"channelName":    chName,
			"status":         "running",
			"doneOutputs":    doneOutputs,
			"estOutputs":     estOutputs,
			"usedClips":      usedCount,
			"totalClips":     totalClips,
			"currentFile":    fileName,
			"encoder":        e.cachedEncoder,
			"avgSecPerVideo": math.Round(avgSec*10) / 10,
			"etaSec":         etaSec,
			"errorCount":     errorCount,
		})

		startTime := time.Now()
		usedEncoder, encErr := e.mergeBatchWithFallback(batch, outPath, settings, chName, fileName)
		elapsed := time.Since(startTime).Seconds()

		if encErr != nil {
			errorCount++
			e.emitLog("error", fmt.Sprintf("[%s] Lỗi ghép %s: %v", chName, fileName, encErr))
			continue
		}

		// Record success & persist merge_history.json immediately.
		clipRels := make([]string, 0, len(batch))
		for _, c := range batch {
			clipRels = append(clipRels, c.RelPath)
			usedSet[c.RelPath] = true
			history.UsedClips = append(history.UsedClips, c.RelPath)
		}

		outDur := batchDur / settings.Speed
		history.Outputs = append(history.Outputs, ShortsOutputRecord{
			FileName:          fileName,
			Clips:             clipRels,
			SourceDurationSec: math.Round(batchDur*100) / 100,
			OutputDurationSec: math.Round(outDur*100) / 100,
			Speed:             settings.Speed,
			Encoder:           usedEncoder,
			CreatedAt:         time.Now().Format(time.RFC3339),
		})
		history.UpdatedAt = time.Now().Format(time.RFC3339)

		if saveErr := saveMergeHistory(outDir, history); saveErr != nil {
			e.emitLog("warn", fmt.Sprintf("[%s] Cảnh báo không lưu được %s: %v", chName, mergeHistoryFilename, saveErr))
		}

		nextIndex++
		doneOutputs++
		newOutputs++
		usedCount += len(batch)
		totalEncodeDuration += elapsed

		avgSec = totalEncodeDuration / float64(newOutputs)
		remOutputs := estimateRemainingOutputs(len(unused)-poolCursor, settings.MinClips)
		estOutputs = doneOutputs + remOutputs
		etaSec = int(math.Round(avgSec * float64(remOutputs)))

		e.emitLog("ok", fmt.Sprintf(
			"[%s] Xong %s (%d clip, %.1fs → %.1fs @ %.2fx, %s, %.1fs)",
			chName, fileName, len(batch), batchDur, outDur, settings.Speed, usedEncoder, elapsed,
		))

		e.emitEvent("editor:progress", map[string]interface{}{
			"channelId":      task.ID,
			"channelName":    chName,
			"status":         "running",
			"doneOutputs":    doneOutputs,
			"estOutputs":     estOutputs,
			"usedClips":      usedCount,
			"totalClips":     totalClips,
			"currentFile":    fileName,
			"encoder":        usedEncoder,
			"avgSecPerVideo": math.Round(avgSec*10) / 10,
			"etaSec":         etaSec,
			"errorCount":     errorCount,
		})
	}

	finalStatus := "done"
	if e.stopRequested.Load() {
		finalStatus = "queued"
	}

	e.emitLog("ok", fmt.Sprintf("=== Xong kênh [%s]: tổng %d video (mới %d) → %s ===", chName, doneOutputs, newOutputs, outDir))
	e.emitEvent("editor:channel_done", map[string]interface{}{
		"channelId":   task.ID,
		"channelName": chName,
		"status":      finalStatus,
		"doneOutputs": doneOutputs,
		"estOutputs":  doneOutputs,
		"usedClips":   usedCount,
		"totalClips":  totalClips,
		"errorCount":  errorCount,
	})
	return finalStatus == "done", newOutputs, errorCount
}

func (e *VideoEditor) mergeBatchWithFallback(
	batch []shortsClipMeta,
	outPath string,
	settings ShortsMergeSettings,
	chName string,
	fileName string,
) (string, error) {
	primaryEnc := e.cachedEncoder
	if primaryEnc == "" {
		primaryEnc = "libx264"
	}

	if primaryEnc != "libx264" {
		gpuTimeout := gpuTimeoutForConcurrency(settings.Concurrency)
		err := e.runFFmpegMerge(batch, outPath, settings, primaryEnc, gpuTimeout)
		if err == nil {
			return primaryEnc, nil
		}
		e.emitLog("warn", fmt.Sprintf("[%s] %s: GPU %s lỗi/timeout (%v) → tự động fallback CPU libx264...", chName, fileName, primaryEnc, err))
	}

	cpuTimeout := cpuEncodeTimeout
	if settings.Concurrency > 1 {
		cpuTimeout = time.Duration(settings.Concurrency) * 300 * time.Second
	}
	if err := e.runFFmpegMerge(batch, outPath, settings, "libx264", cpuTimeout); err != nil {
		return "libx264", err
	}
	return "libx264", nil
}

func (e *VideoEditor) runFFmpegMerge(
	batch []shortsClipMeta,
	finalOutPath string,
	settings ShortsMergeSettings,
	encoder string,
	timeout time.Duration,
) error {
	width, height := parseResolution(settings.Resolution)
	tmpOutPath := finalOutPath + ".tmp.mp4"
	_ = os.Remove(tmpOutPath)

	args := make([]string, 0, len(batch)*2+32)
	args = append(args, "-hide_banner", "-y", "-v", "error")

	for _, clip := range batch {
		args = append(args, "-i", clip.AbsPath)
	}

	filterComplex := buildFilterComplex(batch, width, height, settings.Speed)
	args = append(args,
		"-filter_complex", filterComplex,
		"-map", "[vout]",
		"-map", "[aout]",
	)

	args = append(args, encoderArgs(encoder)...)
	args = append(args,
		"-c:a", "aac",
		"-b:a", "192k",
		"-ar", "48000",
		"-ac", "2",
		"-movflags", "+faststart",
		tmpOutPath,
	)

	ctx, cancel := context.WithTimeout(context.Background(), timeout)
	defer cancel()

	cmd := exec.CommandContext(ctx, e.cachedFFmpeg, args...)
	cmd.SysProcAttr = &syscall.SysProcAttr{HideWindow: true}

	var stderr bytes.Buffer
	cmd.Stderr = &stderr

	err := cmd.Run()
	if err != nil {
		_ = os.Remove(tmpOutPath)
		if errors.Is(ctx.Err(), context.DeadlineExceeded) {
			return fmt.Errorf("timeout vượt quá %.0fs", timeout.Seconds())
		}
		errMsg := strings.TrimSpace(stderr.String())
		if len(errMsg) > 320 {
			errMsg = errMsg[len(errMsg)-320:]
		}
		if errMsg != "" {
			return fmt.Errorf("%v (%s)", err, errMsg)
		}
		return err
	}

	st, statErr := os.Stat(tmpOutPath)
	if statErr != nil || st.Size() < 1024 {
		_ = os.Remove(tmpOutPath)
		return errors.New("file đầu ra rỗng hoặc không hợp lệ")
	}

	_ = os.Remove(finalOutPath)
	if renErr := os.Rename(tmpOutPath, finalOutPath); renErr != nil {
		_ = os.Remove(tmpOutPath)
		return fmt.Errorf("không thể lưu file đích: %w", renErr)
	}
	return nil
}

func buildFilterComplex(batch []shortsClipMeta, width, height int, speed float64) string {
	var b strings.Builder
	n := len(batch)

	for i, clip := range batch {
		// Normalize video: exact frame size with letterbox/pillarbox padding, SAR 1:1, 30fps, yuv420p, reset PTS.
		fmt.Fprintf(&b,
			"[%d:v]scale=%d:%d:force_original_aspect_ratio=decrease,pad=%d:%d:(ow-iw)/2:(oh-ih)/2:black,setsar=1,fps=30,format=yuv420p,setpts=PTS-STARTPTS[v%d];",
			i, width, height, width, height, i,
		)

		// Normalize audio: 48kHz stereo fltp. Pad/trim to clip duration so cumulative A/V drift stays < 50ms.
		durStr := fmt.Sprintf("%.3f", clip.Duration)
		if clip.HasAudio {
			fmt.Fprintf(&b,
				"[%d:a]aresample=48000,aformat=sample_fmts=fltp:channel_layouts=stereo,asetpts=PTS-STARTPTS,apad,atrim=0:%s[a%d];",
				i, durStr, i,
			)
		} else {
			fmt.Fprintf(&b,
				"anullsrc=r=48000:cl=stereo,aformat=sample_fmts=fltp:channel_layouts=stereo,atrim=0:%s,asetpts=PTS-STARTPTS[a%d];",
				durStr, i,
			)
		}
	}

	for i := 0; i < n; i++ {
		fmt.Fprintf(&b, "[v%d][a%d]", i, i)
	}
	fmt.Fprintf(&b, "concat=n=%d:v=1:a=1[vcat][acat];", n)

	if math.Abs(speed-1.0) > 0.001 {
		fmt.Fprintf(&b, "[vcat]setpts=PTS/%.4f,fps=30[vout];", speed)
		fmt.Fprintf(&b, "[acat]atempo=%.4f[aout]", speed)
	} else {
		b.WriteString("[vcat]fps=30[vout];[acat]anull[aout]")
	}

	return b.String()
}

func encoderArgs(encoder string) []string {
	switch encoder {
	case "h264_nvenc":
		return []string{"-c:v", "h264_nvenc", "-preset", "p4", "-cq", "22", "-pix_fmt", "yuv420p"}
	case "h264_amf":
		return []string{"-c:v", "h264_amf", "-quality", "balanced", "-rc", "cqp", "-qp_i", "22", "-qp_p", "22", "-pix_fmt", "yuv420p"}
	case "h264_qsv":
		return []string{"-c:v", "h264_qsv", "-preset", "medium", "-global_quality", "22", "-pix_fmt", "yuv420p"}
	default:
		return []string{"-c:v", "libx264", "-preset", "veryfast", "-crf", "20", "-pix_fmt", "yuv420p"}
	}
}

func encoderDisplayName(encoder string) string {
	switch encoder {
	case "h264_nvenc":
		return "GPU NVIDIA NVENC (Fallback CPU libx264: Bật)"
	case "h264_amf":
		return "GPU AMD AMF (Fallback CPU libx264: Bật)"
	case "h264_qsv":
		return "GPU Intel QuickSync (Fallback CPU libx264: Bật)"
	case "libx264":
		return "CPU libx264 (veryfast)"
	default:
		return "Chưa phát hiện"
	}
}

func (e *VideoEditor) detectCapabilities() {
	e.detectOnce.Do(func() {
		ffmpegPath, err := resolveEditorFFmpegPath()
		if err != nil {
			e.cachedEncErrStr = err.Error()
			return
		}
		e.cachedFFmpeg = ffmpegPath
		e.cachedFFprobe = resolveEditorFFprobePath(ffmpegPath)
		e.cachedEncoder = detectBestH264Encoder(ffmpegPath)
	})
}

func resolveEditorFFmpegPath() (string, error) {
	if p, err := getFFmpegPath(); err == nil && p != "" {
		return p, nil
	}
	if p, err := exec.LookPath("ffmpeg.exe"); err == nil {
		return p, nil
	}
	if p, err := exec.LookPath("ffmpeg"); err == nil {
		return p, nil
	}
	return "", errors.New("không tìm thấy ffmpeg.exe")
}

func resolveEditorFFprobePath(ffmpegPath string) string {
	candidates := make([]string, 0, 5)
	if ffmpegPath != "" {
		candidates = append(candidates, filepath.Join(filepath.Dir(ffmpegPath), "ffprobe.exe"))
	}
	if exePath, err := os.Executable(); err == nil {
		exeDir := filepath.Dir(exePath)
		candidates = append(candidates,
			filepath.Join(exeDir, "ffprobe.exe"),
			filepath.Join(exeDir, "bin", "ffprobe.exe"),
		)
	}
	candidates = append(candidates, filepath.Join(GetAppDataDir(), "ffprobe.exe"))

	for _, c := range candidates {
		if _, err := os.Stat(c); err == nil {
			return c
		}
	}
	if p, err := exec.LookPath("ffprobe.exe"); err == nil {
		return p
	}
	if p, err := exec.LookPath("ffprobe"); err == nil {
		return p
	}
	return ""
}

func detectBestH264Encoder(ffmpegPath string) string {
	candidates := []string{"h264_nvenc", "h264_amf", "h264_qsv"}
	for _, enc := range candidates {
		ctx, cancel := context.WithTimeout(context.Background(), 6*time.Second)
		cmd := exec.CommandContext(ctx, ffmpegPath,
			"-hide_banner", "-v", "error",
			"-f", "lavfi", "-i", "color=black:s=256x256:d=0.1",
			"-c:v", enc,
			"-f", "null", "-",
		)
		cmd.SysProcAttr = &syscall.SysProcAttr{HideWindow: true}
		err := cmd.Run()
		cancel()
		if err == nil {
			return enc
		}
	}
	return "libx264"
}

func (e *VideoEditor) probeClip(absPath, relPath string) (shortsClipMeta, error) {
	if e.cachedFFprobe != "" {
		meta, err := probeWithFFprobe(e.cachedFFprobe, absPath, relPath)
		if err == nil {
			return meta, nil
		}
	}
	return probeWithFFmpeg(e.cachedFFmpeg, absPath, relPath)
}

func probeWithFFprobe(ffprobePath, absPath, relPath string) (shortsClipMeta, error) {
	ctx, cancel := context.WithTimeout(context.Background(), probeClipTimeout)
	defer cancel()

	cmd := exec.CommandContext(ctx, ffprobePath,
		"-v", "error",
		"-show_entries", "format=duration:stream=codec_type,duration",
		"-of", "json",
		absPath,
	)
	cmd.SysProcAttr = &syscall.SysProcAttr{HideWindow: true}

	out, err := cmd.Output()
	if err != nil {
		return shortsClipMeta{}, err
	}

	var parsed ffprobeJSON
	if err := json.Unmarshal(out, &parsed); err != nil {
		return shortsClipMeta{}, err
	}

	meta := shortsClipMeta{
		AbsPath: absPath,
		RelPath: relPath,
	}

	var videoDur float64
	for _, s := range parsed.Streams {
		switch s.CodecType {
		case "video":
			meta.HasVideo = true
			if d, err := strconv.ParseFloat(s.Duration, 64); err == nil && d > 0 {
				videoDur = d
			}
		case "audio":
			meta.HasAudio = true
		}
	}

	if d, err := strconv.ParseFloat(parsed.Format.Duration, 64); err == nil && d > 0 {
		meta.Duration = d
	}
	if videoDur > 0 {
		meta.Duration = videoDur
	}

	if !meta.HasVideo || meta.Duration <= 0 {
		return meta, errors.New("không có video stream hoặc thời lượng = 0")
	}
	return meta, nil
}

func probeWithFFmpeg(ffmpegPath, absPath, relPath string) (shortsClipMeta, error) {
	ctx, cancel := context.WithTimeout(context.Background(), probeClipTimeout)
	defer cancel()

	cmd := exec.CommandContext(ctx, ffmpegPath, "-hide_banner", "-i", absPath)
	cmd.SysProcAttr = &syscall.SysProcAttr{HideWindow: true}

	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	_ = cmd.Run() // ffmpeg -i without output always exits non-zero

	text := stderr.String()
	meta := shortsClipMeta{
		AbsPath:  absPath,
		RelPath:  relPath,
		HasVideo: reFFmpegVideo.MatchString(text),
		HasAudio: reFFmpegAudio.MatchString(text),
	}

	m := reFFmpegDuration.FindStringSubmatch(text)
	if len(m) == 4 {
		hh, _ := strconv.ParseFloat(m[1], 64)
		mm, _ := strconv.ParseFloat(m[2], 64)
		ss, _ := strconv.ParseFloat(m[3], 64)
		meta.Duration = hh*3600 + mm*60 + ss
	}

	if !meta.HasVideo || meta.Duration <= 0 {
		return meta, errors.New("không đọc được thông tin video")
	}
	return meta, nil
}

func collectValidMP4s(srcDir, outDir string) ([]string, error) {
	srcAbs, _ := filepath.Abs(srcDir)
	outAbs := ""
	if outDir != "" && outDir != "." {
		outAbs, _ = filepath.Abs(outDir)
	}
	outPrefix := ""
	if outAbs != "" {
		outPrefix = strings.ToLower(filepath.Clean(outAbs)) + string(os.PathSeparator)
	}

	clips := make([]string, 0, 128)
	err := filepath.WalkDir(srcAbs, func(path string, d os.DirEntry, walkErr error) error {
		if walkErr != nil {
			return nil
		}
		if d.IsDir() {
			// Avoid scanning outDir if the user put outDir inside srcDir.
			if outAbs != "" && strings.EqualFold(filepath.Clean(path), filepath.Clean(outAbs)) {
				return filepath.SkipDir
			}
			return nil
		}

		lowerPath := strings.ToLower(filepath.Clean(path))
		if outPrefix != "" && strings.HasPrefix(lowerPath, outPrefix) {
			return nil
		}

		name := d.Name()
		lowerName := strings.ToLower(name)
		if !strings.HasSuffix(lowerName, ".mp4") {
			return nil
		}
		// Skip incomplete/temp artifacts.
		if strings.HasSuffix(lowerName, ".tmp.mp4") ||
			strings.HasSuffix(lowerName, ".part.mp4") ||
			strings.HasPrefix(lowerName, ".") {
			return nil
		}

		info, err := d.Info()
		if err != nil || info.Size() == 0 {
			return nil
		}

		rel, err := filepath.Rel(srcAbs, path)
		if err != nil {
			return nil
		}
		clips = append(clips, filepath.ToSlash(rel))
		return nil
	})
	if err != nil {
		return nil, err
	}
	sort.Strings(clips)
	return clips, nil
}

func loadMergeHistory(outDir string) ShortsMergeHistory {
	h := ShortsMergeHistory{
		UsedClips: []string{},
		Outputs:   []ShortsOutputRecord{},
	}
	if strings.TrimSpace(outDir) == "" || outDir == "." {
		return h
	}
	data, err := os.ReadFile(filepath.Join(outDir, mergeHistoryFilename))
	if err != nil {
		return h
	}
	if err := json.Unmarshal(data, &h); err != nil {
		return ShortsMergeHistory{
			UsedClips: []string{},
			Outputs:   []ShortsOutputRecord{},
		}
	}
	if h.UsedClips == nil {
		h.UsedClips = []string{}
	}
	if h.Outputs == nil {
		h.Outputs = []ShortsOutputRecord{}
	}
	return h
}

func saveMergeHistory(outDir string, history ShortsMergeHistory) error {
	if err := os.MkdirAll(outDir, 0755); err != nil {
		return err
	}
	data, err := json.MarshalIndent(history, "", "  ")
	if err != nil {
		return err
	}
	target := filepath.Join(outDir, mergeHistoryFilename)
	tmp := target + ".tmp"
	if err := os.WriteFile(tmp, data, 0644); err != nil {
		return err
	}
	_ = os.Remove(target)
	return os.Rename(tmp, target)
}

func buildUsedSet(h ShortsMergeHistory) map[string]bool {
	set := make(map[string]bool, len(h.UsedClips))
	for _, c := range h.UsedClips {
		norm := filepath.ToSlash(strings.TrimSpace(c))
		if norm != "" {
			set[norm] = true
			set[strings.ToLower(norm)] = true
		}
	}
	return set
}

func isClipUsed(rel string, usedSet map[string]bool) bool {
	if usedSet[rel] || usedSet[strings.ToLower(rel)] {
		return true
	}
	return false
}

func findNextOutputIndex(outDir string, history ShortsMergeHistory) int {
	maxIdx := len(history.Outputs)
	for _, rec := range history.Outputs {
		if m := reOutputIndex.FindStringSubmatch(strings.ToLower(rec.FileName)); len(m) == 2 {
			if n, err := strconv.Atoi(m[1]); err == nil && n > maxIdx {
				maxIdx = n
			}
		}
	}
	entries, err := os.ReadDir(outDir)
	if err == nil {
		for _, ent := range entries {
			if ent.IsDir() {
				continue
			}
			if m := reOutputIndex.FindStringSubmatch(strings.ToLower(ent.Name())); len(m) == 2 {
				if n, err := strconv.Atoi(m[1]); err == nil && n > maxIdx {
					maxIdx = n
				}
			}
		}
	}
	return maxIdx + 1
}

func deriveChannelName(srcDir, outDir string) string {
	base := filepath.Base(srcDir)
	lower := strings.ToLower(strings.TrimSpace(base))
	genericNames := map[string]bool{
		"video gốc":  true,
		"video goc":  true,
		"gốc":        true,
		"goc":        true,
		"videos":     true,
		"video":      true,
		"clips":      true,
		"raw":        true,
		"source":     true,
		"src":        true,
		"input":      true,
		"shorts":     true,
		"downloaded": true,
	}
	if genericNames[lower] {
		parent := filepath.Base(filepath.Dir(srcDir))
		if parent != "" && parent != "." && parent != string(os.PathSeparator) {
			return parent
		}
	}
	if base == "" || base == "." || base == string(os.PathSeparator) {
		return filepath.Base(outDir)
	}
	return base
}

func gpuTimeoutForConcurrency(concurrency int) time.Duration {
	switch {
	case concurrency <= 1:
		return gpuEncodeTimeout
	case concurrency == 2:
		return 240 * time.Second
	case concurrency == 3:
		return 300 * time.Second
	default:
		return 360 * time.Second
	}
}

func normalizeSettings(s ShortsMergeSettings) ShortsMergeSettings {
	if s.Speed < 0.5 || s.Speed > 2.0 || math.IsNaN(s.Speed) {
		s.Speed = 1.1
	}
	if s.MinClips < 2 {
		s.MinClips = 5
	}
	if s.MinClips > 50 {
		s.MinClips = 50
	}
	if s.MinDurationSec < 5 {
		s.MinDurationSec = 60
	}
	if s.Resolution != "1920x1080" {
		s.Resolution = "1080x1920"
	}
	if s.Concurrency < 1 {
		s.Concurrency = 1
	}
	if s.Concurrency > 4 {
		s.Concurrency = 4
	}
	return s
}

func parseResolution(res string) (int, int) {
	if res == "1920x1080" {
		return 1920, 1080
	}
	return 1080, 1920
}

func estimateRemainingOutputs(remainingClips, minClips int) int {
	if remainingClips <= 0 {
		return 0
	}
	if minClips < 2 {
		minClips = 5
	}
	return remainingClips / minClips
}

func (e *VideoEditor) emitLog(level, message string) {
	e.emitEvent("editor:log", map[string]interface{}{
		"level":   level,
		"message": message,
		"time":    time.Now().Format("15:04:05"),
	})
}

func (e *VideoEditor) emitEvent(name string, payload interface{}) {
	if e.ctx != nil {
		wailsruntime.EventsEmit(e.ctx, name, payload)
	}
}
