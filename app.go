package main

import (
	"bufio"
	"bytes"
	"context"
	"crypto/sha256"
	"embed"
	"encoding/csv"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"sort"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"time"

	wailsruntime "github.com/wailsapp/wails/v2/pkg/runtime"
	toast "git.sr.ht/~jackmordaunt/go-toast/v2"
)

//go:embed build/bin/yt-dlp.exe build/bin/ffmpeg.exe
var bundledBinaries embed.FS

// ============ SESSION CONSTANTS ============

// GetPortableSessionDir - Lấy đường dẫn thư mục Session theo chế độ Portable
// Lưu tại thư mục chứa file .exe để tiện mang sang máy khác
func GetPortableSessionDir() string {
	// Lấy đường dẫn thư mục của executable đang chạy
	exePath, err := os.Executable()
	if err != nil {
		// Fallback: sử dụng AppData nếu không lấy được exe path
		userDir, _ := os.UserHomeDir()
		return filepath.Join(userDir, "AppData", "Local", "MASYS Video Downloader", "Sessions")
	}

	// Lấy thư mục chứa executable
	exeDir := filepath.Dir(exePath)

	// Tạo thư mục Sessions trong thư mục portable
	sessionDir := filepath.Join(exeDir, "Sessions")

	// Tạo thư mục nếu chưa tồn tại
	if err := os.MkdirAll(sessionDir, 0755); err != nil {
		fmt.Printf("[WARNING] Khong the tao thu muc portable session: %v\n", err)
	}

	return sessionDir
}

// GetSessionDir - Lấy đường dẫn thư mục Session (động, không hardcode)
// Tự động tạo thư mục nếu chưa tồn tại
func GetSessionDir() string {
	userDir, err := os.UserHomeDir()
	if err != nil {
		// Fallback to temp directory
		userDir = os.TempDir()
	}

	// Sử dụng AppData/Local cho Windows
	sessionDir := filepath.Join(userDir, "AppData", "Local", "MASYS Video Downloader", "Sessions")

	// Tạo thư mục nếu chưa tồn tại
	if err := os.MkdirAll(sessionDir, 0755); err != nil {
		fmt.Printf("[WARNING] Khong the tao thu muc session: %v\n", err)
	}

	return sessionDir
}

// GetAppDataDir - Lấy đường dẫn thư mục AppData của ứng dụng
func GetAppDataDir() string {
	userDir, err := os.UserHomeDir()
	if err != nil {
		userDir = os.TempDir()
	}

	appDataDir := filepath.Join(userDir, "AppData", "Local", "MASYS Video Downloader")

	// Tạo thư mục nếu chưa tồn tại
	if err := os.MkdirAll(appDataDir, 0755); err != nil {
		fmt.Printf("[WARNING] Khong the tao thu muc appdata: %v\n", err)
	}

	return appDataDir
}

// SelectSessionDirectory - Mở hộp thoại để người dùng chọn thư mục lưu Session
// Lưu đường dẫn đã chọn vào biến global userSelectedSessionDir
// Trả về đường dẫn đã chọn hoặc chuỗi rỗng nếu hủy
func (a *App) SelectSessionDirectory() string {
	result, err := wailsruntime.OpenDirectoryDialog(a.ctx, wailsruntime.OpenDialogOptions{
		Title: "Chọn thư mục lưu file Session",
	})
	if err != nil {
		fmt.Printf("[SESSION] Lỗi mở hộp thoại: %v\n", err)
		return ""
	}
	if result == "" {
		fmt.Printf("[SESSION] Người dùng hủy chọn thư mục\n")
		return ""
	}

	// Lưu vào biến global
	userSelectedSessionDir = result
	fmt.Printf("[SESSION] Đã chọn thư mục: %s\n", result)

	// Đảm bảo thư mục tồn tại
	if err := os.MkdirAll(result, 0755); err != nil {
		fmt.Printf("[SESSION] Lỗi tạo thư mục: %v\n", err)
	}

	return result
}

// GetSessionDirectory - Lấy thư mục Session đã được người dùng chọn
// Nếu chưa chọn, trả về chuỗi rỗng
func (a *App) GetSessionDirectory() string {
	return userSelectedSessionDir
}

// Global variable to track current progress file being used
var currentProgressFile string

// Global variable to store user-selected session directory
var userSelectedSessionDir string

// Global variables for v1.1 Sequential Queue
var (
	downloadCounter    int = 0 // Global counter for file naming
	downloadCounterMu sync.Mutex
)

type App struct {
	ctx context.Context
}

type DownloadJob struct {
	ID        int
	URL       string
	OutputDir string
	Quality   string
}

// ChannelInfo - Thông tin kênh cho việc tạo folder/file chuẩn hóa
type ChannelInfo struct {
	User     string // Username/Channel ID (vd: a11_k40ndc)
	Platform string // Platform name (vd: tiktok, facebook)
	FolderName string // Folder name format: {User}_{Platform} (vd: a11_k40ndc_tiktok)
	URL      string // Original URL
}

// SequentialDownloadState - Trạng thái cho sequential download
type SequentialDownloadState struct {
	CurrentChannel    string
	TotalChannels     int
	CurrentChannelIndex int
	TotalVideos       int
	DownloadedVideos  int
	SuccessCount      int
	FailedCount       int
}

// ChannelJob - Represents a single channel in the queue
type ChannelJob struct {
	URL       string
	Index     int    // Position in queue (1-based)
	Name      string // Extracted from URL
	Platform  string
	FolderName string // {User}_{Platform} format
	Status    string // pending, scanning, downloading, completed, failed
	TotalVideos int
	DownloadedVideos int
	ErrorMessage string
}

// QueueState - Global queue manager
type QueueState struct {
	Channels    []ChannelJob
	CurrentIndex int
	IsRunning   bool
	IsPaused    bool
	StopRequested atomic.Bool
	mu          sync.RWMutex
}

// SessionRecord - Một dòng trong file CSV (mỗi dòng = 1 video)
type SessionRecord struct {
	ChannelURL   string
	Platform     string
	Username     string
	VideoURL     string
	Title        string
	View        int64
	Status       string // pending, success, error
	ErrorMessage string
}

// Session - Quản lý phiên tải
type Session struct {
	mu          sync.Mutex
	filePath    string
	records     []SessionRecord
	isActive    bool
	sessionID   string
	platform    string
	outputDir   string
	createdAt   time.Time
}

// Global session manager
var (
	globalSession    = &Session{}
	sessionFileMutex sync.Mutex
	legacySession    *SessionState
	sessionMutex     sync.RWMutex
)

// ============ PAUSED SESSION STATE ============

// PausedSessionInfo - Lưu thông tin phiên đang tạm dừng
var pausedSessionInfo = struct {
	SessionFile   string
	OutputDir    string
	PendingCount int
	TotalCount   int
	HasSession   bool
}{}

// SetPausedSession - Lưu thông tin phiên tạm dừng khi chọn thư mục
func SetPausedSession(sessionFile, outputDir string, pendingCount, totalCount int) {
	pausedSessionInfo = struct {
		SessionFile   string
		OutputDir    string
		PendingCount int
		TotalCount   int
		HasSession   bool
	}{
		SessionFile:   sessionFile,
		OutputDir:    outputDir,
		PendingCount: pendingCount,
		TotalCount:   totalCount,
		HasSession:   true,
	}
	fmt.Printf("[SESSION] Đã lưu phiên tạm dừng: %s, Pending: %d/%d\n", sessionFile, pendingCount, totalCount)
}

// GetPausedSession - Lấy thông tin phiên tạm dừng
func GetPausedSession() map[string]interface{} {
	if !pausedSessionInfo.HasSession {
		return map[string]interface{}{
			"hasSession": false,
		}
	}

	return map[string]interface{}{
		"hasSession":   true,
		"sessionFile":  pausedSessionInfo.SessionFile,
		"outputDir":    pausedSessionInfo.OutputDir,
		"pendingCount": pausedSessionInfo.PendingCount,
		"totalCount":  pausedSessionInfo.TotalCount,
		"message":     fmt.Sprintf("Có %d/%d video đang chờ tải", pausedSessionInfo.PendingCount, pausedSessionInfo.TotalCount),
	}
}

// ClearPausedSession - Xóa thông tin phiên tạm dừng
func ClearPausedSession() {
	pausedSessionInfo = struct {
		SessionFile   string
		OutputDir    string
		PendingCount int
		TotalCount   int
		HasSession   bool
	}{}
	fmt.Printf("[SESSION] Đã xóa phiên tạm dừng\n")
}

// ResumePausedSession - Kích hoạt lại phiên đang tạm dừng và tiếp tục tải
// Gọi hàm này khi user bấm nút "Tiếp tục" trên giao diện
func (a *App) ResumePausedSession(quality string) map[string]interface{} {
	fmt.Printf("[SESSION] ResumePausedSession được gọi\n")

	// Kiểm tra có phiên tạm dừng không
	if !pausedSessionInfo.HasSession || pausedSessionInfo.SessionFile == "" {
		fmt.Printf("[SESSION] Không có phiên tạm dừng nào\n")
		return map[string]interface{}{
			"success": false,
			"error":   "Không có phiên nào đang tạm dừng",
		}
	}

	// Kiểm tra outputDir
	if pausedSessionInfo.OutputDir == "" {
		fmt.Printf("[SESSION] Lỗi: OutputDir trống\n")
		return map[string]interface{}{
			"success": false,
			"error":   "Chưa chọn thư mục lưu video",
		}
	}

	sessionFile := pausedSessionInfo.SessionFile
	outputDir := pausedSessionInfo.OutputDir

	fmt.Printf("[SESSION] Kích hoạt lại phiên: %s\n", sessionFile)

	// Đọc file CSV để lấy danh sách video pending
	content, err := os.ReadFile(sessionFile)
	if err != nil {
		fmt.Printf("[SESSION] Lỗi đọc file: %v\n", err)
		return map[string]interface{}{
			"success": false,
			"error":   "Không thể đọc file session: " + err.Error(),
		}
	}

	lines := strings.Split(string(content), "\n")
	var pendingURLs []string

	for i, line := range lines {
		if i == 0 || strings.TrimSpace(line) == "" {
			continue
		}

		record := parseCsvLine(line)
		if record.Status == "pending" && record.VideoURL != "" {
			pendingURLs = append(pendingURLs, record.VideoURL)
		}
	}

	if len(pendingURLs) == 0 {
		fmt.Printf("[SESSION] Không có video pending nào\n")
		// Xóa trạng thái tạm dừng
		ClearPausedSession()
		return map[string]interface{}{
			"success": false,
			"error":   "Không có video nào đang chờ tải",
		}
	}

	fmt.Printf("[SESSION] Bắt đầu tải %d video pending\n", len(pendingURLs))

	// Thiết lập global session để các hàm update có thể sử dụng
	globalSession.filePath = sessionFile
	globalSession.isActive = true
	sessionCSVPath = sessionFile

	// Bắt đầu tải với progress tracking
	results := a.StartBatchDownloadWithProgress(pendingURLs, outputDir, quality, 3, sessionFile)

	// Đếm kết quả
	successCount := 0
	failedCount := 0
	for _, r := range results {
		if success, ok := r["success"].(bool); ok && success {
			successCount++
		} else {
			failedCount++
		}
	}

	// Kiểm tra xem còn video pending không
	remainingPending := 0
	newContent, _ := os.ReadFile(sessionFile)
	newLines := strings.Split(string(newContent), "\n")
	for i, line := range newLines {
		if i == 0 || strings.TrimSpace(line) == "" {
			continue
		}
		record := parseCsvLine(line)
		if record.Status == "pending" {
			remainingPending++
		}
	}

	if remainingPending == 0 {
		// Hoàn thành - xóa trạng thái tạm dừng
		ClearPausedSession()
		fmt.Printf("[SESSION] Phiên đã hoàn thành!\n")
	} else {
		// Cập nhật lại số pending
		pausedSessionInfo.PendingCount = remainingPending
		pausedSessionInfo.TotalCount = pausedSessionInfo.TotalCount - successCount
		fmt.Printf("[SESSION] Còn %d video pending\n", remainingPending)
	}

	return map[string]interface{}{
		"success":          true,
		"sessionFile":      sessionFile,
		"totalPending":     len(pendingURLs),
		"successCount":     successCount,
		"failedCount":      failedCount,
		"remainingPending": remainingPending,
		"message":          fmt.Sprintf("Đã tải %d/%d video", successCount, len(pendingURLs)),
	}
}

// ActivateLastSession - Tự động tìm và kích hoạt phiên gần nhất
// YÊU CẦU: Người dùng phải chọn thư mục Session trước bằng SelectSessionDirectory()
func (a *App) ActivateLastSession(outputDir string) map[string]interface{} {
	fmt.Printf("[SESSION] ActivateLastSession được gọi - outputDir: %s\n", outputDir)

	// Kiểm tra đã chọn thư mục Session chưa
	if userSelectedSessionDir == "" {
		return map[string]interface{}{
			"success":    false,
			"hasSession": false,
			"message":    "Chưa chọn thư mục lưu Session",
		}
	}

	// Tìm phiên gần nhất
	sessionFile, pendingCount, totalCount, err := a.findLatestSession()
	if err != nil {
		fmt.Printf("[SESSION] Lỗi: %v\n", err)
		return map[string]interface{}{
			"success":    false,
			"hasSession": false,
			"error":      err.Error(),
		}
	}

	if sessionFile == "" {
		fmt.Printf("[SESSION] Không tìm thấy phiên nào\n")
		return map[string]interface{}{
			"success":    false,
			"hasSession": false,
			"message":    "Chưa có phiên nào được tạo",
		}
	}

	if pendingCount == 0 {
		fmt.Printf("[SESSION] Phiên không có video pending nào\n")
		return map[string]interface{}{
			"success":    false,
			"hasSession": true,
			"message":    "Phiên đã hoàn thành - không còn video nào đang chờ",
		}
	}

	// Lưu thông tin phiên tạm dừng
	SetPausedSession(sessionFile, outputDir, pendingCount, totalCount)

	// Thiết lập global session
	globalSession.filePath = sessionFile
	globalSession.isActive = true
	sessionCSVPath = sessionFile

	// Trích xuất danh sách video pending
	pendingURLs := getPendingURLsFromSession(sessionFile)

	fmt.Printf("[SESSION] Đã kích hoạt phiên: %s với %d video pending\n", sessionFile, pendingCount)

	return map[string]interface{}{
		"success":      true,
		"hasSession":   true,
		"sessionFile":   sessionFile,
		"pendingCount": pendingCount,
		"totalCount":   totalCount,
		"pendingURLs":  pendingURLs,
		"message":      fmt.Sprintf("Đã kích hoạt: %d/%d video đang chờ tải", pendingCount, totalCount),
	}
}

// findLatestSession - Tìm phiên gần nhất và trả về thông tin (method của App)
func (a *App) findLatestSession() (string, int, int, error) {
	sessionDir := userSelectedSessionDir

	// Kiểm tra thư mục tồn tại
	if _, err := os.Stat(sessionDir); os.IsNotExist(err) {
		return "", 0, 0, fmt.Errorf("thư mục session không tồn tại")
	}

	// Đọc danh sách file
	files, err := os.ReadDir(sessionDir)
	if err != nil {
		return "", 0, 0, fmt.Errorf("không thể đọc thư mục: %w", err)
	}

	var latestFile os.DirEntry
	var latestTime int64
	for _, f := range files {
		if !f.IsDir() && strings.HasPrefix(f.Name(), "session_") && strings.HasSuffix(f.Name(), ".csv") {
			info, _ := f.Info()
			if info.ModTime().Unix() > latestTime {
				latestTime = info.ModTime().Unix()
				latestFile = f
			}
		}
	}

	if latestFile == nil {
		return "", 0, 0, nil // Không có session nào
	}

	filePath := filepath.Join(sessionDir, latestFile.Name())

	// Đếm video trong file
	content, err := os.ReadFile(filePath)
	if err != nil {
		return "", 0, 0, fmt.Errorf("không thể đọc file: %w", err)
	}

	lines := strings.Split(string(content), "\n")
	pendingCount := 0
	totalCount := 0

	for i, line := range lines {
		if i == 0 || strings.TrimSpace(line) == "" {
			continue
		}
		totalCount++
		record := parseCsvLine(line)
		if record.Status == "pending" {
			pendingCount++
		}
	}

	return filePath, pendingCount, totalCount, nil
}

// getPendingURLsFromSession - Trích xuất danh sách URL từ video pending
func getPendingURLsFromSession(sessionFile string) []string {
	content, err := os.ReadFile(sessionFile)
	if err != nil {
		return []string{}
	}

	lines := strings.Split(string(content), "\n")
	var urls []string

	for i, line := range lines {
		if i == 0 || strings.TrimSpace(line) == "" {
			continue
		}
		record := parseCsvLine(line)
		if record.Status == "pending" && record.VideoURL != "" {
			urls = append(urls, record.VideoURL)
		}
	}

	return urls
}

// StartResumeFromSession - Bắt đầu tải từ phiên đã được kích hoạt
// Gọi sau khi ActivateLastSession để bắt đầu tải
func (a *App) StartResumeFromSession(quality string) map[string]interface{} {
	fmt.Printf("[SESSION] StartResumeFromSession được gọi\n")

	if !pausedSessionInfo.HasSession {
		return map[string]interface{}{
			"success": false,
			"error":   "Chưa có phiên nào được kích hoạt",
		}
	}

	if pausedSessionInfo.SessionFile == "" || pausedSessionInfo.OutputDir == "" {
		return map[string]interface{}{
			"success": false,
			"error":   "Thông tin phiên không đầy đủ",
		}
	}

	sessionFile := pausedSessionInfo.SessionFile
	outputDir := pausedSessionInfo.OutputDir

	// Lấy danh sách pending URLs
	pendingURLs := getPendingURLsFromSession(sessionFile)
	if len(pendingURLs) == 0 {
		ClearPausedSession()
		return map[string]interface{}{
			"success": false,
			"error":   "Không có video nào đang chờ tải",
		}
	}

	// Thiết lập global session
	globalSession.filePath = sessionFile
	globalSession.isActive = true
	sessionCSVPath = sessionFile

	// Bắt đầu tải
	results := a.StartBatchDownloadWithProgress(pendingURLs, outputDir, quality, 3, sessionFile)

	// Đếm kết quả
	successCount := 0
	failedCount := 0
	for _, r := range results {
		if success, ok := r["success"].(bool); ok && success {
			successCount++
		} else {
			failedCount++
		}
	}

	// Kiểm tra còn pending không
	remaining := len(getPendingURLsFromSession(sessionFile))
	if remaining == 0 {
		ClearPausedSession()
	}

	return map[string]interface{}{
		"success":     true,
		"totalCount":  len(pendingURLs),
		"successCount": successCount,
		"failedCount": failedCount,
		"remaining":  remaining,
		"message":    fmt.Sprintf("Đã tải %d/%d video", successCount, len(pendingURLs)),
	}
}

// CheckAndLoadPausedSession - Kiểm tra và tải phiên tạm dừng khi chọn thư mục
// YÊU CẦU: Người dùng phải chọn thư mục Session trước bằng SelectSessionDirectory()
func (a *App) CheckAndLoadPausedSession(outputDir string) map[string]interface{} {
	fmt.Printf("[SESSION] CheckAndLoadPausedSession - outputDir: %s\n", outputDir)

	// Kiểm tra đã chọn thư mục Session chưa
	if userSelectedSessionDir == "" {
		fmt.Printf("[SESSION] Chưa chọn thư mục Session\n")
		return map[string]interface{}{
			"hasSession": false,
			"message":   "Chưa chọn thư mục lưu Session",
		}
	}

	// Tìm phiên gần nhất trong thư mục do người dùng chọn
	pending, sessionFile, err := LoadPendingSession(userSelectedSessionDir)
	if err != nil || sessionFile == "" {
		fmt.Printf("[SESSION] Không tìm thấy phiên nào\n")
		return map[string]interface{}{
			"hasSession": false,
			"message":   "Không có phiên nào đang chờ trong thư mục đã chọn",
		}
	}

	if len(pending) == 0 {
		fmt.Printf("[SESSION] Phiên tồn tại nhưng không có video pending\n")
		return map[string]interface{}{
			"hasSession": false,
			"message":   "Phiên đã hoàn thành hoặc không có video pending",
		}
	}

	// Lưu thông tin phiên tạm dừng
	// Đếm tổng số video trong file
	content, _ := os.ReadFile(sessionFile)
	lines := strings.Split(string(content), "\n")
	totalCount := 0
	for i, line := range lines {
		if i == 0 || strings.TrimSpace(line) == "" {
			continue
		}
		totalCount++
	}

	SetPausedSession(sessionFile, outputDir, len(pending), totalCount)

	fmt.Printf("[SESSION] Đã tìm thấy phiên tạm dừng với %d video pending\n", len(pending))

	return map[string]interface{}{
		"hasSession":   true,
		"sessionFile":   sessionFile,
		"pendingCount":  len(pending),
		"totalCount":    totalCount,
		"message":      fmt.Sprintf("Có %d/%d video đang chờ tải - Bấm 'Tiếp tục' để kích hoạt", len(pending), totalCount),
	}
}

// ============ SESSION CSV FUNCTIONS ============

// InitSessionCSV - Tạo file CSV mới với header trong thư mục session (standalone function)
func InitSessionCSV(outputDir string) (string, error) {
	sessionFileMutex.Lock()
	defer sessionFileMutex.Unlock()

	// Kiểm tra người dùng đã chọn thư mục Session chưa
	if userSelectedSessionDir == "" {
		return "", fmt.Errorf("chưa chọn thư mục lưu Session. Vui lòng bấm nút 'Chọn thư mục Session' trước")
	}

	// Sử dụng thư mục do người dùng chọn
	targetDir := userSelectedSessionDir

	// Tạo thư mục nếu chưa có
	if err := os.MkdirAll(targetDir, os.ModePerm); err != nil {
		return "", fmt.Errorf("không thể tạo thư mục session: %w", err)
	}

	// Tạo tên file với timestamp
	timeStr := time.Now().Format("20060102_150405")
	fileName := fmt.Sprintf("session_%s.csv", timeStr)

	// Tạo đường dẫn file tuyệt đối
	absoluteFilePath := filepath.Join(targetDir, fileName)

	fmt.Printf("[SESSION] Tạo file tại: %s\n", absoluteFilePath)

	// Tạo file với header
	header := "Channel_URL,Platform,Username,Video_URL,Title,View,Status,Error_Message\n"
	if err := os.WriteFile(absoluteFilePath, []byte(header), 0644); err != nil {
		return "", fmt.Errorf("không thể tạo file session: %w", err)
	}

	// Cập nhật biến Global để hàm Update biết đường gọi
	globalSession = &Session{
		filePath: absoluteFilePath,
		records:  make([]SessionRecord, 0),
		isActive: true,
	}
	sessionCSVPath = absoluteFilePath

	fmt.Printf("[SESSION] Đã tạo file thành công: %s\n", absoluteFilePath)

	return absoluteFilePath, nil
}

// AddVideoToSession - Thêm video vào file CSV (khi quét kênh xong)
func AddVideoToSession(channelURL, platform, username, videoURL, title string, viewCount int64) error {
	sessionFileMutex.Lock()
	defer sessionFileMutex.Unlock()

	if globalSession.filePath == "" {
		return fmt.Errorf("chưa có session đang hoạt động")
	}

	// Mở file, append dòng mới
	f, err := os.OpenFile(globalSession.filePath, os.O_APPEND|os.O_WRONLY, 0644)
	if err != nil {
		return fmt.Errorf("không thể mở file session: %w", err)
	}
	defer f.Close()

	// Format CSV row
	row := fmt.Sprintf("%s,%s,%s,%s,%s,%d,%s,%s\n",
		escapeCSV(channelURL),
		escapeCSV(platform),
		escapeCSV(username),
		escapeCSV(videoURL),
		escapeCSV(title),
		viewCount,
		"pending",
		"")
	f.WriteString(row)

	// Cập nhật memory cache
	globalSession.records = append(globalSession.records, SessionRecord{
		ChannelURL:   channelURL,
		Platform:     platform,
		Username:     username,
		VideoURL:     videoURL,
		Title:        title,
		View:        viewCount,
		Status:       "pending",
		ErrorMessage: "",
	})

	return nil
}

// AddVideosToSession - Thêm nhiều video vào session (gọi từ frontend)
func (a *App) AddVideosToSession(videos []map[string]string) map[string]interface{} {
	sessionFileMutex.Lock()
	defer sessionFileMutex.Unlock()

	if globalSession.filePath == "" {
		return map[string]interface{}{
			"success": false,
			"error":   "Chưa có session đang hoạt động",
		}
	}

	added := 0
	for _, v := range videos {
		channelURL := v["channelURL"]
		platform := v["platform"]
		username := v["username"]
		videoURL := v["videoURL"]
		title := v["title"]
		viewCountStr := v["viewCount"]
		var viewCount int64
		if viewCountStr != "" {
			if vc, err := strconv.ParseInt(viewCountStr, 10, 64); err == nil {
				viewCount = vc
			}
		}

		if channelURL == "" || videoURL == "" {
			continue
		}

		// Mở file, append dòng mới
		f, err := os.OpenFile(globalSession.filePath, os.O_APPEND|os.O_WRONLY, 0644)
		if err != nil {
			continue
		}

		row := fmt.Sprintf("%s,%s,%s,%s,%s,%d,%s,%s\n",
			escapeCSV(channelURL),
			escapeCSV(platform),
			escapeCSV(username),
			escapeCSV(videoURL),
			escapeCSV(title),
			viewCount,
			"pending",
			"")
		f.WriteString(row)
		f.Close()

		globalSession.records = append(globalSession.records, SessionRecord{
			ChannelURL:   channelURL,
			Platform:     platform,
			Username:     username,
			VideoURL:     videoURL,
			Title:        title,
			View:        viewCount,
			Status:       "pending",
			ErrorMessage: "",
		})
		added++
	}

	return map[string]interface{}{
		"success": true,
		"added":   added,
	}
}

// InitSessionCSVWrapper - Wrapper method để expose InitSessionCSV cho Wails bindings
// Nếu đã có session đang hoạt động, trả về file đó thay vì tạo mới
func (a *App) InitSessionCSVWrapper(outputDir string) map[string]interface{} {
	// Kiểm tra nếu đã có session đang hoạt động (từ ActivateLastSession hoặc LoadLatestPendingSession)
	sessionFileMutex.Lock()
	hasExistingSession := globalSession != nil && globalSession.filePath != "" && globalSession.isActive
	sessionFileMutex.Unlock()

	if hasExistingSession {
		fmt.Printf("[SESSION] Reusing existing session file: %s\n", globalSession.filePath)
		return map[string]interface{}{
			"success":     true,
			"sessionFile": globalSession.filePath,
			"reused":      true,
		}
	}

	// Không có session → tạo mới
	filePath, err := InitSessionCSV(outputDir)
	if err != nil {
		return map[string]interface{}{
			"success": false,
			"error":   err.Error(),
		}
	}
	return map[string]interface{}{
		"success":     true,
		"sessionFile": filePath,
		"reused":      false,
	}
}

// normalizeURL - Chuẩn hóa URL để so sánh (loại bỏ query params không cần thiết, trailing slash, etc.)
func normalizeURL(url string) string {
	url = strings.TrimSpace(url)
	url = strings.TrimRight(url, "/")

	// Loại bỏ query params trừ một số trường hợp đặc biệt (vd: live stream)
	if strings.Contains(url, "?") {
		baseURL := strings.Split(url, "?")[0]
		if baseURL != "" {
			url = baseURL
		}
	}

	// Chuẩn hóa www -> non-www
	url = strings.Replace(url, "www.", "", 1)

	// Chuẩn hóa youtu.be -> youtube.com/watch
	if strings.Contains(url, "youtu.be/") {
		videoID := strings.TrimPrefix(url, "https://youtu.be/")
		videoID = strings.TrimPrefix(videoID, "http://youtu.be/")
		videoID = strings.Split(videoID, "?")[0]
		videoID = strings.Split(videoID, "&")[0]
		url = "https://youtube.com/watch?v=" + videoID
	}

	return url
}

// UpdateVideoStatusInSession - Cập nhật status video trong session CSV
// Ghi đè toàn bộ file để đảm bảo dữ liệu được lưu đúng
func (a *App) UpdateVideoStatusInSession(videoURL, status, errorMsg string) map[string]interface{} {
	sessionFileMutex.Lock()
	defer sessionFileMutex.Unlock()

	trimmedVideoURL := strings.TrimSpace(videoURL)
	trimmedStatus := strings.TrimSpace(status)
	trimmedError := strings.TrimSpace(errorMsg)

	// Normalize URL để so sánh
	normalizedInputURL := normalizeURL(trimmedVideoURL)

	// ======== LOG ĐỂ DEBUG ========
	log.Printf("=======> UPDATE ĐANG MỞ FILE TẠI: %s <=======", globalSession.filePath)
	fmt.Printf("=======> UPDATE ĐANG MỞ FILE TẠI: %s <=======\n", globalSession.filePath)

	fmt.Printf("[SESSION] UpdateVideoStatusInSession - URL: %s (normalized: %s), Status: %s\n", trimmedVideoURL, normalizedInputURL, trimmedStatus)

	// Kiểm tra globalSession
	if globalSession == nil || globalSession.filePath == "" {
		fmt.Printf("[SESSION] LỖI: globalSession rỗng hoặc filePath trống\n")
		return map[string]interface{}{
			"success": false,
			"error":   "Chưa có session đang hoạt động",
		}
	}

	filePath := globalSession.filePath
	fmt.Printf("[SESSION] File session: %s\n", filePath)

	// Đọc toàn bộ file
	content, err := os.ReadFile(filePath)
	if err != nil {
		fmt.Printf("[SESSION] LỖI đọc file: %v\n", err)
		return map[string]interface{}{
			"success": false,
			"error":   err.Error(),
		}
	}

	// Parse CSV - tách thành mảng 2D
	lines := strings.Split(string(content), "\n")
	var allLines [][]string

	found := false
	updatedLine := -1

	for i, line := range lines {
		trimmedLine := strings.TrimSpace(line)
		if trimmedLine == "" {
			continue
		}

		cols := parseCSVLine(line)

		if i == 0 {
			// Header row - keep as is
			allLines = append(allLines, cols)
			continue
		}

		allLines = append(allLines, cols)

		// Tìm dòng chứa videoURL (so sánh cột thứ 4 = Video_URL)
		if len(cols) >= 4 {
			trimmedColURL := strings.TrimSpace(cols[3])
			normalizedColURL := normalizeURL(trimmedColURL)

			// So sánh cả URL gốc và URL đã normalize
			if trimmedColURL == trimmedVideoURL || normalizedColURL == normalizedInputURL {
				fmt.Printf("[SESSION] Tìm thấy video ở dòng %d: %s (so với %s)\n", i, trimmedColURL, trimmedVideoURL)
			// Cập nhật status (cột 6) và error (cột 7)
			cols[5] = trimmedStatus
			cols[6] = trimmedError
				allLines[len(allLines)-1] = cols
				found = true
				updatedLine = i
			}
		}
	}

	if !found {
		fmt.Printf("[SESSION] CẢNH BÁO: Không tìm thấy URL '%s' (sau khi normalize: '%s') trong file CSV!\n", trimmedVideoURL, normalizedInputURL)
		// In ra một vài dòng đầu để debug
		for i, line := range lines {
			if i > 0 && i < 5 {
				cols := parseCSVLine(line)
				if len(cols) >= 4 {
					fmt.Printf("[DEBUG] Dòng %d, cột 4: %s\n", i, cols[3])
				}
			}
		}
		return map[string]interface{}{
			"success": false,
			"error":   "Không tìm thấy video trong session",
		}
	}

	// Ghi đè toàn bộ file
	var sb strings.Builder
	for _, cols := range allLines {
		for j, col := range cols {
			if j > 0 {
				sb.WriteString(",")
			}
			// Escape CSV values chứa ký tự đặc biệt
			if strings.ContainsAny(col, ",\"\n") {
				escaped := strings.ReplaceAll(col, "\"", "\"\"")
				sb.WriteString("\"" + escaped + "\"")
			} else {
				sb.WriteString(col)
			}
		}
		sb.WriteString("\n")
	}

	newContent := sb.String()
	if err := os.WriteFile(filePath, []byte(newContent), 0644); err != nil {
		fmt.Printf("[SESSION] LỖI ghi file: %v\n", err)
		return map[string]interface{}{
			"success": false,
			"error":   err.Error(),
		}
	}

	fmt.Printf("[SESSION] Đã cập nhật dòng %d thành status '%s'\n", updatedLine, trimmedStatus)

	// Cập nhật memory cache
	if globalSession != nil && globalSession.records != nil {
		for i := range globalSession.records {
			normalizedRecordURL := normalizeURL(globalSession.records[i].VideoURL)
			if strings.TrimSpace(globalSession.records[i].VideoURL) == trimmedVideoURL || normalizedRecordURL == normalizedInputURL {
				globalSession.records[i].Status = trimmedStatus
				globalSession.records[i].ErrorMessage = trimmedError
				break
			}
		}
	}

	return map[string]interface{}{
		"success": true,
	}
}

// updateSessionStatusInternal - Internal helper để cập nhật session (gọi từ goroutine download)
// KHÔNG lock mutex - caller phải đảm bảo thread safety
func updateSessionStatusInternal(videoURL, status, errorMsg string) error {
	if globalSession == nil || globalSession.filePath == "" {
		fmt.Printf("[SESSION] updateSessionStatusInternal: globalSession rỗng, bỏ qua update\n")
		return nil // Không có session thì không cần update
	}

	trimmedVideoURL := strings.TrimSpace(videoURL)
	trimmedStatus := strings.TrimSpace(status)
	trimmedError := strings.TrimSpace(errorMsg)

	// Normalize URL để so sánh
	normalizedInputURL := normalizeURL(trimmedVideoURL)

	fmt.Printf("[SESSION] updateSessionStatusInternal - URL: %s (normalized: %s), Status: %s\n", trimmedVideoURL, normalizedInputURL, trimmedStatus)

	filePath := globalSession.filePath

	content, err := os.ReadFile(filePath)
	if err != nil {
		return fmt.Errorf("đọc file session lỗi: %w", err)
	}

	lines := strings.Split(string(content), "\n")
	var allLines [][]string
	found := false
	updatedLine := -1

	for i, line := range lines {
		trimmedLine := strings.TrimSpace(line)
		if trimmedLine == "" {
			continue
		}

		cols := parseCSVLine(line)
		allLines = append(allLines, cols)

		// Tìm dòng chứa videoURL (cột 4)
		if i > 0 && len(cols) >= 4 {
			trimmedColURL := strings.TrimSpace(cols[3])
			normalizedColURL := normalizeURL(trimmedColURL)

			// So sánh cả URL gốc và URL đã normalize
			if trimmedColURL == trimmedVideoURL || normalizedColURL == normalizedInputURL {
				fmt.Printf("[SESSION] Tìm thấy video ở dòng %d\n", i)
				cols[5] = trimmedStatus
				cols[6] = trimmedError
				allLines[len(allLines)-1] = cols
				found = true
				updatedLine = i
				break // chỉ cập nhật dòng đầu tiên tìm được
			}
		}
	}

	if !found {
		fmt.Printf("[SESSION] CẢNH BÁO: Không tìm thấy URL '%s' (normalized: '%s') trong file CSV!\n", trimmedVideoURL, normalizedInputURL)
		return nil // Không tìm thấy thì không lỗi
	}

	// Ghi đè toàn bộ file
	var sb strings.Builder
	for _, cols := range allLines {
		for j, col := range cols {
			if j > 0 {
				sb.WriteString(",")
			}
			if strings.ContainsAny(col, ",\"\n") {
				escaped := strings.ReplaceAll(col, "\"", "\"\"")
				sb.WriteString("\"" + escaped + "\"")
			} else {
				sb.WriteString(col)
			}
		}
		sb.WriteString("\n")
	}

	newContent := sb.String()
	if err := os.WriteFile(filePath, []byte(newContent), 0644); err != nil {
		return fmt.Errorf("ghi file session lỗi: %w", err)
	}

	fmt.Printf("[SESSION] Đã cập nhật dòng %d thành '%s'\n", updatedLine, trimmedStatus)

	// Cập nhật memory cache
	if globalSession != nil && globalSession.records != nil {
		for i := range globalSession.records {
			if strings.TrimSpace(globalSession.records[i].VideoURL) == trimmedVideoURL {
				globalSession.records[i].Status = trimmedStatus
				globalSession.records[i].ErrorMessage = trimmedError
				break
			}
		}
	}

	return nil
}

// UpdateVideoStatus - Cập nhật status của một video trong CSV (internal, gọi sau khi đã lock)
func UpdateVideoStatus(videoURL, newStatus, errorMsg string) error {
	sessionFileMutex.Lock()
	defer sessionFileMutex.Unlock()

	if globalSession.filePath == "" {
		return fmt.Errorf("chưa có session đang hoạt động")
	}

	// Normalize URL để so sánh
	normalizedInputURL := normalizeURL(videoURL)

	// Đọc lại toàn bộ file
	content, err := os.ReadFile(globalSession.filePath)
	if err != nil {
		return fmt.Errorf("không thể đọc file session: %w", err)
	}

	lines := strings.Split(string(content), "\n")

	// Tìm và cập nhật dòng chứa videoURL
	found := false
	for i, line := range lines {
		if i == 0 || strings.TrimSpace(line) == "" {
			continue
		}

		cols := parseCSVLine(line)
		if len(cols) >= 4 {
			trimmedColURL := strings.TrimSpace(cols[3])
			normalizedColURL := normalizeURL(trimmedColURL)

			// So sánh cả URL gốc và URL đã normalize
			if cols[3] == videoURL || normalizedColURL == normalizedInputURL {
				lines[i] = fmt.Sprintf("%s,%s,%s,%s,%s,%s,%s",
					escapeCSV(cols[0]),
					escapeCSV(cols[1]),
					escapeCSV(cols[2]),
					escapeCSV(cols[3]), // Giữ nguyên URL gốc trong file
					cols[4],            // Giữ nguyên View
					newStatus,
					escapeCSV(errorMsg))
				found = true
				break
			}
		}
	}

	if !found {
		return fmt.Errorf("không tìm thấy video trong session: %s", videoURL)
	}

	// Ghi đè toàn bộ file
	newContent := strings.Join(lines, "\n")
	if err := os.WriteFile(globalSession.filePath, []byte(newContent), 0644); err != nil {
		return fmt.Errorf("không thể ghi file session: %w", err)
	}

	// Cập nhật memory cache
	for i := range globalSession.records {
		normalizedRecordURL := normalizeURL(globalSession.records[i].VideoURL)
		if globalSession.records[i].VideoURL == videoURL || normalizedRecordURL == normalizedInputURL {
			globalSession.records[i].Status = newStatus
			globalSession.records[i].ErrorMessage = errorMsg
			break
		}
	}

	return nil
}

// UpdateBatchVideoStatus - Cập nhật status cho nhiều video cùng lúc (chỉ ghi file 1 lần)
func (a *App) UpdateBatchVideoStatus(videos []map[string]interface{}) map[string]interface{} {
	sessionFileMutex.Lock()
	defer sessionFileMutex.Unlock()

	if globalSession == nil || globalSession.filePath == "" {
		return map[string]interface{}{"success": false, "error": "Khong co session dang hoat dong"}
	}

	content, err := os.ReadFile(globalSession.filePath)
	if err != nil {
		return map[string]interface{}{"success": false, "error": err.Error()}
	}

	lines := strings.Split(string(content), "\n")
	updated := 0

	for _, v := range videos {
		videoURL, _ := v["url"].(string)
		newStatus, _ := v["status"].(string)
		errorMsg, _ := v["error"].(string)
		if videoURL == "" || newStatus == "" {
			continue
		}

		trimmedVideoURL := strings.TrimSpace(videoURL)
		normalizedInputURL := normalizeURL(trimmedVideoURL)

		for i, line := range lines {
			if i == 0 || strings.TrimSpace(line) == "" {
				continue
			}
			cols := parseCSVLine(line)
			if len(cols) >= 4 {
				trimmedColURL := strings.TrimSpace(cols[3])
				normalizedColURL := normalizeURL(trimmedColURL)
				if trimmedColURL == trimmedVideoURL || normalizedColURL == normalizedInputURL {
					lines[i] = fmt.Sprintf("%s,%s,%s,%s,%s,%s,%s",
						escapeCSV(cols[0]),
						escapeCSV(cols[1]),
						escapeCSV(cols[2]),
						escapeCSV(cols[3]),
						cols[4],
						newStatus,
						escapeCSV(errorMsg))
					updated++
					break
				}
			}
		}
	}

	if updated > 0 {
		newContent := strings.Join(lines, "\n")
		if err := os.WriteFile(globalSession.filePath, []byte(newContent), 0644); err != nil {
			return map[string]interface{}{"success": false, "error": err.Error()}
		}
	}

	fmt.Printf("[SESSION] UpdateBatchVideoStatus: da cap nhat %d video\n", updated)
	return map[string]interface{}{"success": true, "updated": updated}
}

// LoadPendingSession - Khôi phục phiên chưa hoàn thành (auto-resume khi app khởi động)
// Sử dụng tham số outputDir được truyền vào
func LoadPendingSession(outputDir string) ([]SessionRecord, string, error) {
	sessionFileMutex.Lock()
	defer sessionFileMutex.Unlock()

	// Sử dụng tham số outputDir được truyền vào
	sessionDir := outputDir

	fmt.Printf("[SESSION] LoadPendingSession - Đang tìm phiên mới nhất tại: %s\n", sessionDir)

	// Kiểm tra thư mục session có tồn tại không
	if _, err := os.Stat(sessionDir); os.IsNotExist(err) {
		fmt.Printf("[SESSION] Không có thư mục session: %s\n", sessionDir)
		return nil, "", nil // Không có session
	}

	// Tìm file session mới nhất
	files, err := os.ReadDir(sessionDir)
	if err != nil {
		return nil, "", fmt.Errorf("không thể đọc thư mục Sessions: %w", err)
	}

	var latestFile os.DirEntry
	var latestTime int64
	for _, f := range files {
		if !f.IsDir() && strings.HasPrefix(f.Name(), "session_") && strings.HasSuffix(f.Name(), ".csv") {
			info, _ := f.Info()
			if info.ModTime().Unix() > latestTime {
				latestTime = info.ModTime().Unix()
				latestFile = f
			}
		}
	}

	if latestFile == nil {
		fmt.Printf("[SESSION] Không tìm thấy file session nào\n")
		return nil, "", nil // Không có session nào
	}

	// Đọc file và lọc pending
	filePath := filepath.Join(sessionDir, latestFile.Name())
	fmt.Printf("[SESSION] Tìm thấy phiên gần nhất: %s\n", filePath)
	
	content, err := os.ReadFile(filePath)
	if err != nil {
		return nil, "", fmt.Errorf("không thể đọc file session: %w", err)
	}

	lines := strings.Split(string(content), "\n")
	var pending []SessionRecord

	for i, line := range lines {
		if i == 0 || strings.TrimSpace(line) == "" {
			continue
		}

		record := parseCsvLine(line)
		if record.Status == "pending" {
			pending = append(pending, record)
		}
	}

	// Set global session
	globalSession.filePath = filePath
	globalSession.isActive = true
	sessionCSVPath = filePath

	fmt.Printf("[SESSION] Khôi phục %d video pending\n", len(pending))
	return pending, filePath, nil
}

// LoadLatestPendingSession - Đọc file phiên MỚI NHẤT và trả về các video đang pending
// YÊU CẦU: Người dùng phải chọn thư mục Session trước bằng SelectSessionDirectory()
func (a *App) LoadLatestPendingSession() map[string]interface{} {
	sessionFileMutex.Lock()
	defer sessionFileMutex.Unlock()

	// Kiểm tra người dùng đã chọn thư mục Session chưa
	if userSelectedSessionDir == "" {
		return map[string]interface{}{
			"success":      false,
			"message":      "Chưa chọn thư mục lưu Session",
			"pendingVideos": []SessionRecord{},
			"totalCount":   0,
		}
	}

	sessionDir := userSelectedSessionDir

	fmt.Printf("[AUTO-RESUME] Đang tìm phiên mới nhất tại: %s\n", sessionDir)

	// Kiểm tra thư mục có tồn tại không
	if _, err := os.Stat(sessionDir); os.IsNotExist(err) {
		fmt.Printf("[AUTO-RESUME] Thư mục không tồn tại: %s\n", sessionDir)
		return map[string]interface{}{
			"success":      false,
			"message":      "Thư mục Session không tồn tại",
			"pendingVideos": []SessionRecord{},
			"totalCount":   0,
		}
	}

	// Đọc toàn bộ file trong thư mục
	files, err := os.ReadDir(sessionDir)
	if err != nil {
		fmt.Printf("[AUTO-RESUME] LỖI đọc thư mục: %v\n", err)
		return map[string]interface{}{
			"success":      false,
			"message":      "Không thể đọc thư mục phiên",
			"pendingVideos": []SessionRecord{},
			"totalCount":   0,
		}
	}

	// Lọc ra các file .csv và lưu tên
	var csvFiles []string
	for _, f := range files {
		if !f.IsDir() && strings.HasSuffix(strings.ToLower(f.Name()), ".csv") {
			csvFiles = append(csvFiles, f.Name())
		}
	}

	if len(csvFiles) == 0 {
		fmt.Printf("[AUTO-RESUME] Không có file CSV nào\n")
		return map[string]interface{}{
			"success":      false,
			"message":      "Không có file phiên nào",
			"pendingVideos": []SessionRecord{},
			"totalCount":   0,
		}
	}

	// ============ SẮP XẾP GIẢM DẦN (Z -> A) ============
	// Vì tên file là session_YYYYMMDD_HHmmss.csv
	// Sort Z->A sẽ đưa file mới nhất lên ĐẦU
	sort.Sort(sort.Reverse(sort.StringSlice(csvFiles)))

	// Lấy file mới nhất (đầu mảng sau khi sort giảm dần)
	latestFileName := csvFiles[0]
	latestFilePath := filepath.Join(sessionDir, latestFileName)

	fmt.Printf("[AUTO-RESUME] File mới nhất: %s\n", latestFilePath)

	// ============ ĐỌC FILE VÀ LỌC PENDING ============
	content, err := os.ReadFile(latestFilePath)
	if err != nil {
		fmt.Printf("[AUTO-RESUME] LỖI đọc file: %v\n", err)
		return map[string]interface{}{
			"success":      false,
			"message":      "Không thể đọc file phiên",
			"pendingVideos": []SessionRecord{},
			"totalCount":   0,
		}
	}

	// Parse CSV
	reader := csv.NewReader(strings.NewReader(string(content)))
	records, err := reader.ReadAll()
	if err != nil {
		fmt.Printf("[AUTO-RESUME] LỖI parse CSV: %v\n", err)
		return map[string]interface{}{
			"success":      false,
			"message":      "Không thể đọc nội dung CSV",
			"pendingVideos": []SessionRecord{},
			"totalCount":   0,
		}
	}

	// Bỏ qua dòng Header, lọc các dòng pending
	var pendingVideos []SessionRecord
	for i, row := range records {
		// Bỏ qua dòng Header (i == 0)
		if i == 0 {
			continue
		}

		// Bỏ qua dòng trống
		if len(row) == 0 || (len(row) == 1 && strings.TrimSpace(row[0]) == "") {
			continue
		}

		// Đảm bảo đủ 8 cột (Title, View, Status, ErrorMessage)
		for len(row) < 8 {
			row = append(row, "")
		}

		// Detect format: dựa vào số cột để xác định format
		// Format mới (8 cột): ChannelURL,Platform,Username,VideoURL,Title,View,Status,ErrorMessage
		// Format cũ có View (7 cột): ChannelURL,Platform,Username,VideoURL,View,Status,ErrorMessage
		// Format cũ không View (6 cột): ChannelURL,Platform,Username,VideoURL,Status,ErrorMessage
		var title string
		var view int64
		var status string
		var errMsg string

		switch len(row) {
		case 6:
			// Format cũ: 6 cột (không có View, không có Title)
			view = 0
			status = strings.TrimSpace(row[4])
			errMsg = strings.TrimSpace(row[5])
		case 7:
			// Format cũ: 7 cột (có View, không có Title)
			view = parseInt64Safe(row[4])
			status = strings.TrimSpace(row[5])
			errMsg = strings.TrimSpace(row[6])
		default:
			// Format mới: 8+ cột (có Title và View)
			title = strings.TrimSpace(row[4])
			view = parseInt64Safe(row[5])
			status = strings.TrimSpace(row[6])
			errMsg = strings.TrimSpace(row[7])
		}

		if status == "pending" {
			pendingVideos = append(pendingVideos, SessionRecord{
				ChannelURL:   strings.TrimSpace(row[0]),
				Platform:     strings.TrimSpace(row[1]),
				Username:     strings.TrimSpace(row[2]),
				VideoURL:     strings.TrimSpace(row[3]),
				Title:        title,
				View:         view,
				Status:       status,
				ErrorMessage: errMsg,
			})
		}
	}

	totalCount := len(records) - 1 // Trừ header
	fmt.Printf("[AUTO-RESUME] Tìm thấy %d/%d video pending\n", len(pendingVideos), totalCount)

	// Kiểm tra nếu không có video pending nào
	if len(pendingVideos) == 0 {
		fmt.Printf("[AUTO-RESUME] File mới nhất không có video pending nào\n")
		return map[string]interface{}{
			"success":      false,
			"message":      "Không có video nào đang chờ trong phiên mới nhất",
			"pendingVideos": []SessionRecord{},
			"totalCount":   totalCount,
			"sessionFile":   latestFilePath,
		}
	}

	// Lưu vào global session để các hàm khác có thể sử dụng
	globalSession.filePath = latestFilePath
	globalSession.isActive = true

	return map[string]interface{}{
		"success":      true,
		"message":      fmt.Sprintf("Tìm thấy %d/%d video đang chờ", len(pendingVideos), totalCount),
		"pendingVideos": pendingVideos,
		"totalCount":   totalCount,
		"pendingCount": len(pendingVideos),
		"sessionFile":   latestFilePath,
		"sessionFileName": latestFileName,
	}
}

// ImportSessionCSV - Mở hộp thoại chọn file CSV và đọc các video pending
// Người dùng tự chọn file CSV để khôi phục phiên tải
func (a *App) ImportSessionCSV() map[string]interface{} {
	sessionFileMutex.Lock()
	defer sessionFileMutex.Unlock()

	// Mở hộp thoại chọn file CSV
	filePath, err := wailsruntime.OpenFileDialog(a.ctx, wailsruntime.OpenDialogOptions{
		Title:           "Chọn file Session CSV để khôi phục",
		Filters:         []wailsruntime.FileFilter{{DisplayName: "CSV Files", Pattern: "*.csv"}},
	})

	if err != nil {
		fmt.Printf("[IMPORT] Lỗi mở hộp thoại: %v\n", err)
		return map[string]interface{}{
			"success":       false,
			"message":       "Không thể mở hộp thoại chọn file",
			"pendingVideos": []SessionRecord{},
		}
	}

	// Người dùng hủy (không chọn file)
	if filePath == "" {
		fmt.Printf("[IMPORT] Người dùng hủy chọn file\n")
		return map[string]interface{}{
			"success":       false,
			"message":       "Đã hủy",
			"pendingVideos": []SessionRecord{},
		}
	}

	fmt.Printf("[IMPORT] File được chọn: %s\n", filePath)

	// ============ GÁN LẠI BIẾN GLOBAL ============
	// QUAN TRỌNG: Gán vào sessionCSVPath để các hàm UpdateCSVRecord ghi vào đúng file này
	sessionCSVPath = filePath
	// Cũng gán vào globalSession để đồng bộ
	globalSession.filePath = filePath
	globalSession.isActive = true

	// ============ ĐỌC FILE CSV ============
	content, err := os.ReadFile(filePath)
	if err != nil {
		fmt.Printf("[IMPORT] Lỗi đọc file: %v\n", err)
		return map[string]interface{}{
			"success":       false,
			"message":       "Không thể đọc file đã chọn",
			"pendingVideos": []SessionRecord{},
		}
	}

	// Parse CSV
	reader := csv.NewReader(strings.NewReader(string(content)))
	records, err := reader.ReadAll()
	if err != nil {
		fmt.Printf("[IMPORT] Lỗi parse CSV: %v\n", err)
		return map[string]interface{}{
			"success":       false,
			"message":       "File không hợp lệ hoặc không đọc được",
			"pendingVideos": []SessionRecord{},
		}
	}

	// Kiểm tra file rỗng
	if len(records) <= 1 {
		fmt.Printf("[IMPORT] File không có dữ liệu\n")
		return map[string]interface{}{
			"success":       false,
			"message":       "File trống hoặc không có dữ liệu video",
			"pendingVideos": []SessionRecord{},
		}
	}

	// Lọc các dòng theo trạng thái
	var allVideos []SessionRecord
	totalVideos := 0
	pendingCount := 0
	successCount := 0
	errorCount := 0

	// Populate globalSession.records với tất cả các video trong file
	globalSession.records = make([]SessionRecord, 0)

	for i, row := range records {
		// Bỏ qua dòng Header (i == 0)
		if i == 0 {
			continue
		}

		// Bỏ qua dòng trống
		if len(row) == 0 || (len(row) == 1 && strings.TrimSpace(row[0]) == "") {
			continue
		}

		totalVideos++

		// Đảm bảo đủ 7 cột (ChannelURL, Platform, Username, VideoURL, View, Status, ErrorMessage)
		for len(row) < 8 {
			row = append(row, "")
		}

		// Detect format based on column count
		var title string
		var view int64
		var status, errMsg string

		switch len(row) {
		case 6:
			// Format cũ: 6 cột (không có View, không có Title)
			view = 0
			status = strings.TrimSpace(row[4])
			errMsg = strings.TrimSpace(row[5])
		case 7:
			// Format cũ: 7 cột (có View, không có Title)
			view = parseInt64Safe(row[4])
			status = strings.TrimSpace(row[5])
			errMsg = strings.TrimSpace(row[6])
		default:
			// Format mới: 8+ cột (có Title và View)
			title = strings.TrimSpace(row[4])
			view = parseInt64Safe(row[5])
			status = strings.TrimSpace(row[6])
			errMsg = strings.TrimSpace(row[7])
		}

		record := SessionRecord{
			ChannelURL:   strings.TrimSpace(row[0]),
			Platform:     strings.TrimSpace(row[1]),
			Username:     strings.TrimSpace(row[2]),
			VideoURL:     strings.TrimSpace(row[3]),
			Title:        title,
			View:         view,
			Status:       status,
			ErrorMessage: errMsg,
		}

		// Thêm vào globalSession.records
		globalSession.records = append(globalSession.records, record)

		// Lấy tất cả video (pending, success, error)
		allVideos = append(allVideos, record)

		// Đếm theo trạng thái
		switch record.Status {
		case "pending":
			pendingCount++
		case "success":
			successCount++
		case "error":
			errorCount++
		}
	}

	fmt.Printf("[IMPORT] Tìm thấy %d video (pending: %d, success: %d, error: %d)\n", totalVideos, pendingCount, successCount, errorCount)

	// Luôn trả về thành công với tất cả video
	return map[string]interface{}{
		"success":       true,
		"message":       fmt.Sprintf("Đọc thành công %d video (pending: %d, success: %d, error: %d)", totalVideos, pendingCount, successCount, errorCount),
		"allVideos":     allVideos,
		"totalCount":    totalVideos,
		"pendingCount":  pendingCount,
		"successCount":  successCount,
		"errorCount":    errorCount,
		"sessionFile":   filePath,
	}
}

// parseInt64Safe parses a string to int64 safely, returns 0 on error
func parseInt64Safe(s string) int64 {
	s = strings.TrimSpace(s)
	if s == "" {
		return 0
	}
	if v, err := strconv.ParseInt(s, 10, 64); err == nil {
		return v
	}
	return 0
}

// escapeCSV - Escape ký tự đặc biệt trong CSV
func escapeCSV(s string) string {
	if strings.ContainsAny(s, ",\"\n") {
		return "\"" + strings.ReplaceAll(s, "\"", "\"\"") + "\""
	}
	return s
}

// parseCsvLine - Parse một dòng CSV thành SessionRecord
func parseCsvLine(line string) SessionRecord {
	var cols []string
	inQuotes := false
	var field strings.Builder

	for _, ch := range line {
		switch ch {
		case '"':
			inQuotes = !inQuotes
		case ',':
			if !inQuotes {
				cols = append(cols, field.String())
				field.Reset()
				continue
			}
		}
		field.WriteRune(ch)
	}
	cols = append(cols, field.String())

	if len(cols) < 8 {
		for len(cols) < 8 {
			cols = append(cols, "")
		}
	}

	// Handle backward compatibility: old CSVs have 7 columns (no Title)
	// Format: ChannelURL,Platform,Username,VideoURL,Title?,View?,Status,ErrorMessage
	// If cols[4] looks like a status, it's old format (no Title column)
	if cols[4] == "pending" || cols[4] == "success" || cols[4] == "error" || cols[4] == "downloading" {
		// Old format: cols[4]=View, cols[5]=Status, cols[6]=ErrorMessage
		return SessionRecord{
			ChannelURL:   cols[0],
			Platform:     cols[1],
			Username:     cols[2],
			VideoURL:     cols[3],
			Title:        "",
			View:        parseInt64Safe(cols[4]),
			Status:       cols[5],
			ErrorMessage: cols[6],
		}
	}
	// New format: cols[4]=Title, cols[5]=View, cols[6]=Status, cols[7]=ErrorMessage
	return SessionRecord{
		ChannelURL:   cols[0],
		Platform:     cols[1],
		Username:     cols[2],
		VideoURL:     cols[3],
		Title:        cols[4],
		View:        parseInt64Safe(cols[5]),
		Status:       cols[6],
		ErrorMessage: cols[7],
	}
}

// ============ LEGACY SESSION FUNCTIONS (Để tương thích UI cũ) ============

// SessionState - Quản lý phiên tải (legacy struct)
type SessionState struct {
	ID            string
	CreatedAt     time.Time
	Platform      string
	OutputDir     string
	SessionFile   string
	Channels      []SessionChannel
	CurrentIndex  int
	IsRunning     bool
	IsCompleted   bool
	TotalVideos   int
	DownloadedVideos int
}

type SessionChannel struct {
	URL               string
	FolderName        string
	Platform          string
	Status            string
	VideoURLs         []string
	DownloadedVideos  int
	ErrorMessage      string
}

// CreateSession - Tạo phiên mới (legacy)
func (a *App) CreateSession(outputDir string, platform string, channelURLs []string) map[string]interface{} {
	sessionMutex.Lock()
	defer sessionMutex.Unlock()

	fmt.Printf("[SESSION] CreateSession được gọi với outputDir: %s\n", outputDir)

	// Tạo file session CSV mới trong outputDir/session
	sessionFile, err := InitSessionCSV(outputDir)
	if err != nil {
		return map[string]interface{}{
			"success": false,
			"error":   "Không thể tạo file session: " + err.Error(),
		}
	}

	fmt.Printf("[SESSION] Đã tạo session file: %s\n", sessionFile)

	// Tạo session ID
	sessionID := fmt.Sprintf("%s-%s", strings.ToLower(platform), time.Now().UTC().Format(time.RFC3339))

	// Khởi tạo session state
	*globalSession = Session{
		filePath: sessionFile,
		records:  make([]SessionRecord, 0),
		isActive: true,
	}

	// Thêm các kênh vào session state
	channels := make([]SessionChannel, 0, len(channelURLs))
	for _, url := range channelURLs {
		platformName := getPlatformName(url)
		username := extractUsername(url)
		folderName := fmt.Sprintf("%s_%s", username, platformName)

		channels = append(channels, SessionChannel{
			URL:        url,
			FolderName: folderName,
			Platform:   platformName,
			Status:     "pending",
			VideoURLs:  make([]string, 0),
		})
	}

	// Legacy global session
	legacySession = &SessionState{
		ID:         sessionID,
		CreatedAt:  time.Now(),
		Platform:   strings.ToLower(platform),
		OutputDir:  outputDir,
		SessionFile: sessionFile,
		Channels:   channels,
		CurrentIndex: 0,
		IsRunning:  true,
		IsCompleted: false,
	}

	return map[string]interface{}{
		"success":        true,
		"sessionID":      sessionID,
		"sessionFile":    sessionFile,
		"sessionDir":     filepath.Dir(sessionFile),
		"totalChannels":  len(channels),
	}
}

// LoadSession - Tải session gần nhất (legacy)
// YÊU CẦU: Người dùng phải chọn thư mục Session trước bằng SelectSessionDirectory()
func (a *App) LoadSession(outputDir string) map[string]interface{} {
	sessionMutex.Lock()
	defer sessionMutex.Unlock()

	// Kiểm tra đã chọn thư mục Session chưa
	if userSelectedSessionDir == "" {
		return map[string]interface{}{
			"hasSession": false,
			"message":    "Chưa chọn thư mục lưu Session",
		}
	}

	fmt.Printf("[SESSION] LoadSession - Đang tìm phiên gần nhất tại: %s\n", userSelectedSessionDir)

	pending, sessionFile, err := LoadPendingSession(userSelectedSessionDir)
	if err != nil {
		return map[string]interface{}{
			"hasSession": false,
			"error":      "Không thể đọc session: " + err.Error(),
		}
	}

	if len(pending) == 0 {
		return map[string]interface{}{
			"hasSession": false,
			"message":    "Không có video pending trong session",
		}
	}

	return map[string]interface{}{
		"hasSession":      true,
		"sessionFile":     sessionFile,
		"pendingCount":    len(pending),
		"pendingVideos":   pending,
		"message":         fmt.Sprintf("Có %d video đang chờ tải", len(pending)),
	}
}

// GetCurrentSession - Lấy thông tin phiên hiện tại
func (a *App) GetCurrentSession() map[string]interface{} {
	sessionMutex.RLock()
	defer sessionMutex.RUnlock()

	if legacySession == nil {
		return map[string]interface{}{
			"hasSession": false,
		}
	}

	return map[string]interface{}{
		"hasSession":       legacySession.SessionFile != "",
		"sessionID":        legacySession.ID,
		"sessionFile":      legacySession.SessionFile,
		"platform":         legacySession.Platform,
		"totalChannels":    len(legacySession.Channels),
		"currentIndex":     legacySession.CurrentIndex,
		"isRunning":        legacySession.IsRunning,
		"isCompleted":       legacySession.IsCompleted,
		"totalVideos":      legacySession.TotalVideos,
		"downloadedVideos": legacySession.DownloadedVideos,
		"channels":         legacySession.Channels,
	}
}

// UpdateChannelStatus - Cập nhật trạng thái kênh
func (a *App) UpdateChannelStatus(index int, status string, downloadedVideos int, errorMsg string) {
	sessionMutex.Lock()
	defer sessionMutex.Unlock()

	if legacySession != nil && index >= 0 && index < len(legacySession.Channels) {
		legacySession.Channels[index].Status = status
		legacySession.Channels[index].DownloadedVideos = downloadedVideos
		if errorMsg != "" {
			legacySession.Channels[index].ErrorMessage = errorMsg
		}
		legacySession.DownloadedVideos += downloadedVideos
	}
}

// UpdateChannelVideos - Cập nhật danh sách video của kênh
func (a *App) UpdateChannelVideos(channelURL string, videoURLs []string) {
	sessionMutex.Lock()
	defer sessionMutex.Unlock()

	if legacySession == nil {
		return
	}

	for i := range legacySession.Channels {
		if legacySession.Channels[i].URL == channelURL {
			legacySession.Channels[i].VideoURLs = videoURLs
			legacySession.Channels[i].Status = "scanned"
			legacySession.TotalVideos += len(videoURLs)
			return
		}
	}
}

// MoveToNextChannel - Chuyển sang kênh tiếp theo
func (a *App) MoveToNextChannel() {
	sessionMutex.Lock()
	defer sessionMutex.Unlock()

	if legacySession == nil {
		return
	}

	legacySession.CurrentIndex++
	if legacySession.CurrentIndex >= len(legacySession.Channels) {
		legacySession.IsCompleted = true
		legacySession.IsRunning = false
	}
}

// ClearSession - Xóa session hiện tại
func (a *App) ClearSession() {
	sessionMutex.Lock()
	defer sessionMutex.Unlock()

	if globalSession != nil && globalSession.filePath != "" {
		os.Remove(globalSession.filePath)
	}
	globalSession = &Session{}
	legacySession = nil
}

// ResumeLastSession - Khôi phục và tiếp tục tải phiên gần nhất
// YÊU CẦU: Người dùng phải chọn thư mục Session trước bằng SelectSessionDirectory()
func (a *App) ResumeLastSession(outputDir string, quality string) map[string]interface{} {
	fmt.Printf("[SESSION] ResumeLastSession - Đang khôi phục phiên gần nhất\n")

	// Kiểm tra đã chọn thư mục Session chưa
	if userSelectedSessionDir == "" {
		return map[string]interface{}{
			"success": false,
			"error":   "Chưa chọn thư mục lưu Session",
		}
	}

	// Tìm và đọc file session gần nhất
	pending, sessionFile, err := LoadPendingSession(userSelectedSessionDir)
	if err != nil {
		return map[string]interface{}{
			"success": false,
			"error":   "Không thể đọc session: " + err.Error(),
		}
	}

	if len(pending) == 0 {
		return map[string]interface{}{
			"success": false,
			"error":   "Không có video pending nào để tiếp tục",
		}
	}

	// Trích xuất danh sách URL từ các pending videos
	urls := make([]string, 0)
	for _, record := range pending {
		if record.VideoURL != "" {
			urls = append(urls, record.VideoURL)
		}
	}

	if len(urls) == 0 {
		return map[string]interface{}{
			"success": false,
			"error":   "Không tìm thấy URL video nào trong session",
		}
	}

	fmt.Printf("[SESSION] Khôi phục %d video pending từ: %s\n", len(urls), sessionFile)

	// Bắt đầu tải lại các video pending
	// Sử dụng StartBatchDownloadWithProgress để cập nhật CSV sau mỗi video
	results := a.StartBatchDownloadWithProgress(urls, outputDir, quality, 3, sessionFile)

	// Đếm kết quả
	successCount := 0
	failedCount := 0
	for _, r := range results {
		if success, ok := r["success"].(bool); ok && success {
			successCount++
		} else {
			failedCount++
		}
	}

	return map[string]interface{}{
		"success":       true,
		"sessionFile":    sessionFile,
		"totalPending":  len(urls),
		"successCount":  successCount,
		"failedCount":   failedCount,
		"message":       fmt.Sprintf("Đã tiếp tục tải %d/%d video", successCount, len(urls)),
	}
}

// GetLastSessionInfo - Lấy thông tin phiên gần nhất mà không cần khôi phục
// YÊU CẦU: Người dùng phải chọn thư mục Session trước bằng SelectSessionDirectory()
func (a *App) GetLastSessionInfo() map[string]interface{} {
	sessionFileMutex.Lock()
	defer sessionFileMutex.Unlock()

	// Kiểm tra đã chọn thư mục Session chưa
	if userSelectedSessionDir == "" {
		return map[string]interface{}{
			"hasSession": false,
			"message":    "Chưa chọn thư mục lưu Session",
		}
	}

	// Kiểm tra thư mục session
	sessionDir := userSelectedSessionDir
	if _, err := os.Stat(sessionDir); os.IsNotExist(err) {
		return map[string]interface{}{
			"hasSession": false,
			"message":    "Chưa có session nào được tạo",
		}
	}

	// Tìm file session mới nhất
	files, err := os.ReadDir(sessionDir)
	if err != nil || len(files) == 0 {
		return map[string]interface{}{
			"hasSession": false,
			"message":    "Không tìm thấy session nào",
		}
	}

	var latestFile os.DirEntry
	var latestTime int64
	for _, f := range files {
		if !f.IsDir() && strings.HasPrefix(f.Name(), "session_") && strings.HasSuffix(f.Name(), ".csv") {
			info, _ := f.Info()
			if info.ModTime().Unix() > latestTime {
				latestTime = info.ModTime().Unix()
				latestFile = f
			}
		}
	}

	if latestFile == nil {
		return map[string]interface{}{
			"hasSession": false,
			"message":    "Không tìm thấy session nào",
		}
	}

	filePath := filepath.Join(sessionDir, latestFile.Name())
	info, _ := latestFile.Info()
	modTime := info.ModTime()

	// Đếm số lượng video pending
	content, err := os.ReadFile(filePath)
	if err != nil {
		return map[string]interface{}{
			"hasSession": false,
			"error":     "Không thể đọc file session",
		}
	}

	lines := strings.Split(string(content), "\n")
	pendingCount := 0
	successCount := 0
	failedCount := 0

	for i, line := range lines {
		if i == 0 || strings.TrimSpace(line) == "" {
			continue
		}
		record := parseCsvLine(line)
		switch record.Status {
		case "pending":
			pendingCount++
		case "success":
			successCount++
		case "error":
			failedCount++
		}
	}

	totalVideos := pendingCount + successCount + failedCount

	return map[string]interface{}{
		"hasSession":     totalVideos > 0,
		"sessionFile":    filePath,
		"sessionName":    latestFile.Name(),
		"lastModified":   modTime.Format("2006-01-02 15:04:05"),
		"totalVideos":    totalVideos,
		"pendingCount":   pendingCount,
		"successCount":   successCount,
		"failedCount":    failedCount,
		"message":        fmt.Sprintf("Session: %s | Tổng: %d | Pending: %d | Thành công: %d | Thất bại: %d",
			latestFile.Name(), totalVideos, pendingCount, successCount, failedCount),
	}
}

// StopSession - Dừng phiên hiện tại
func (a *App) StopSession() {
	sessionMutex.Lock()
	defer sessionMutex.Unlock()

	if legacySession != nil {
		legacySession.IsRunning = false
	}
}

// CompleteSession - Đánh dấu phiên hoàn thành
func (a *App) CompleteSession() {
	sessionMutex.Lock()
	defer sessionMutex.Unlock()

	if legacySession != nil {
		legacySession.IsRunning = false
		legacySession.IsCompleted = true
	}
}

// SaveCurrentSessionState - Lưu trạng thái hiện tại vào file session mới khi dừng tải
// YÊU CẦU: Người dùng phải chọn thư mục Session trước bằng SelectSessionDirectory()
func (a *App) SaveCurrentSessionState(sessionDir string, videos []map[string]interface{}) string {
	sessionMutex.Lock()
	defer sessionMutex.Unlock()

	fmt.Printf("[SESSION] SaveCurrentSessionState được gọi, sessionDir: %s, videos count: %d\n", sessionDir, len(videos))

	// Ưu tiên thứ tự: param > userSelectedSessionDir > error
	if sessionDir == "" {
		sessionDir = userSelectedSessionDir
	}

	// Kiểm tra đã chọn thư mục Session chưa
	if sessionDir == "" {
		fmt.Printf("[SESSION] Lỗi: Chưa chọn thư mục lưu Session\n")
		return ""
	}

	// Đảm bảo thư mục tồn tại
	if err := os.MkdirAll(sessionDir, 0755); err != nil {
		fmt.Printf("[SESSION] Lỗi tạo thư mục session: %v\n", err)
		return ""
	}

	// Tạo tên file với timestamp
	timestamp := time.Now().Format("20060102_150405")
	sessionFile := filepath.Join(sessionDir, "session_"+timestamp+".csv")

	// Tạo file CSV - KHỚP VỚI HEADER CỦA InitSessionCSV
	file, err := os.Create(sessionFile)
	if err != nil {
		fmt.Printf("[SESSION] Lỗi tạo file session: %v\n", err)
		return ""
	}
	defer file.Close()

	// Viết header - DÙNG CÙNG FORMAT VỚI InitSessionCSV
	header := "Channel_URL,Platform,Username,Video_URL,Title,View,Status,Error_Message\n"
	file.WriteString(header)

	// Viết từng video
	for _, v := range videos {
		channelURL := getString(v, "channelUrl", "")
		platform := getString(v, "platform", "")
		username := ""
		videoURL := getString(v, "url", "")
		title := getString(v, "title", "")
		viewCount := int64(0)
		status := getString(v, "status", "pending")
		errorMsg := ""

		// Chuyển đổi status
		switch status {
		case "completed":
			status = "success"
		case "downloading":
			status = "pending"
		}

		row := fmt.Sprintf("%s,%s,%s,%s,%s,%d,%s,%s\n",
			escapeCSV(channelURL),
			escapeCSV(platform),
			escapeCSV(username),
			escapeCSV(videoURL),
			escapeCSV(title),
			viewCount,
			escapeCSV(status),
			escapeCSV(errorMsg),
		)
		file.WriteString(row)
	}

	// Cập nhật globalSession
	globalSession = &Session{
		filePath: sessionFile,
		records:  make([]SessionRecord, 0),
		isActive: true,
	}
	sessionCSVPath = sessionFile

	fmt.Printf("[SESSION] Đã lưu trạng thái vào: %s (videos: %d)\n", sessionFile, len(videos))
	return sessionFile
}

// Helper function để lấy string từ map
func getString(m map[string]interface{}, key string, defaultVal string) string {
	if v, ok := m[key].(string); ok {
		return v
	}
	return defaultVal
}

// Global queue instance
var globalQueue = &QueueState{
	Channels:    make([]ChannelJob, 0),
	CurrentIndex: 0,
	IsRunning:   false,
	IsPaused:    false,
}

// GetQueueState returns current queue status
func (a *App) GetQueueState() map[string]interface{} {
	globalQueue.mu.RLock()
	defer globalQueue.mu.RUnlock()

	channels := make([]map[string]interface{}, 0, len(globalQueue.Channels))
	for _, ch := range globalQueue.Channels {
		channels = append(channels, map[string]interface{}{
			"url":              ch.URL,
			"index":            ch.Index,
			"name":             ch.Name,
			"platform":         ch.Platform,
			"folderName":       ch.FolderName,
			"status":           ch.Status,
			"totalVideos":      ch.TotalVideos,
			"downloadedVideos": ch.DownloadedVideos,
			"errorMessage":     ch.ErrorMessage,
		})
	}

	return map[string]interface{}{
		"channels":        channels,
		"currentIndex":     globalQueue.CurrentIndex,
		"isRunning":        globalQueue.IsRunning,
		"isPaused":         globalQueue.IsPaused,
		"totalChannels":    len(globalQueue.Channels),
	}
}

// ClearQueue clears all channels from the queue
func (a *App) ClearQueue() {
	globalQueue.mu.Lock()
	defer globalQueue.mu.Unlock()
	globalQueue.Channels = make([]ChannelJob, 0)
	globalQueue.CurrentIndex = 0
	globalQueue.IsRunning = false
	globalQueue.StopRequested.Store(false)
}

// AddChannelsToQueue adds multiple channels to the queue
func (a *App) AddChannelsToQueue(urls []string) int {
	globalQueue.mu.Lock()
	defer globalQueue.mu.Unlock()

	startIndex := len(globalQueue.Channels) + 1
	for i, url := range urls {
		url = strings.TrimSpace(url)
		if url == "" {
			continue
		}
		if !(strings.HasPrefix(url, "http://") || strings.HasPrefix(url, "https://")) {
			continue
		}

		platform := getPlatformName(url)
		username := extractUsername(url)
		folderName := fmt.Sprintf("%s_%s", username, platform)

		job := ChannelJob{
			URL:        url,
			Index:      startIndex + i,
			Name:       username,
			Platform:   platform,
			FolderName: folderName,
			Status:     "pending",
		}
		globalQueue.Channels = append(globalQueue.Channels, job)
	}

	return len(globalQueue.Channels)
}

// StartSequentialQueue - Main entry point for sequential queue processing
// This runs on a separate goroutine to avoid blocking Wails UI
func (a *App) StartSequentialQueue(outputDir string, quality string, threads int) {
	// Reset global stop flag
	stopRequested.Store(false)
	globalQueue.StopRequested.Store(false)

	// Emit queue started event
	wailsruntime.EventsEmit(a.ctx, "queue-started", map[string]interface{}{
		"totalChannels": len(globalQueue.Channels),
	})

	// Process each channel sequentially
	for i := 0; i < len(globalQueue.Channels); i++ {
		// Check if stopped
		if globalQueue.StopRequested.Load() {
			wailsruntime.EventsEmit(a.ctx, "queue-stopped", map[string]interface{}{})
			return
		}

		// Update current index
		globalQueue.mu.Lock()
		globalQueue.CurrentIndex = i
		globalQueue.Channels[i].Status = "processing"
		currentChannel := globalQueue.Channels[i]
		globalQueue.mu.Unlock()

		// Emit channel started event
		wailsruntime.EventsEmit(a.ctx, "channel-started", map[string]interface{}{
			"channelIndex":  i + 1,
			"totalChannels": len(globalQueue.Channels),
			"channelName":   currentChannel.FolderName,
			"channelURL":    currentChannel.URL,
		})

		// Process channel: scan -> download -> update CSV
		successCount, failedCount := a.processChannelSequential(&globalQueue.Channels[i], outputDir, quality, threads)

		// Update channel status
		globalQueue.mu.Lock()
		if failedCount > 0 && successCount == 0 {
			globalQueue.Channels[i].Status = "failed"
		} else {
			globalQueue.Channels[i].Status = "completed"
		}
		globalQueue.Channels[i].DownloadedVideos = successCount
		globalQueue.Channels[i].TotalVideos = successCount + failedCount
		globalQueue.mu.Unlock()

		// Emit channel completed event
		wailsruntime.EventsEmit(a.ctx, "channel-completed", map[string]interface{}{
			"channelIndex":  i + 1,
			"totalChannels": len(globalQueue.Channels),
			"channelName":   currentChannel.FolderName,
			"successCount":  successCount,
			"failedCount":   failedCount,
		})

		// Small delay before next channel (avoid rate limiting)
		if i < len(globalQueue.Channels)-1 && !globalQueue.StopRequested.Load() {
			time.Sleep(2 * time.Second)
		}
	}

	// Emit queue completed event
	wailsruntime.EventsEmit(a.ctx, "queue-completed", map[string]interface{}{
		"totalChannels": len(globalQueue.Channels),
	})

	// Show system notification
	a.ShowSystemNotification("Queue Completed", fmt.Sprintf("Downloaded from %d channels", len(globalQueue.Channels)))
}

// processChannelSequential - Scan channel and download all videos sequentially
func (a *App) processChannelSequential(channel *ChannelJob, outputDir string, quality string, threads int) (successCount int, failedCount int) {
	// Step 1: Scan channel to get video URLs
	fmt.Printf("[QUEUE] Scanning channel: %s\n", channel.URL)

	wailsruntime.EventsEmit(a.ctx, "channel-scanning", map[string]interface{}{
		"channelName": channel.FolderName,
		"channelURL":  channel.URL,
	})

	videoURLs := a.GetChannelVideos(channel.URL)

	if len(videoURLs) == 0 {
		fmt.Printf("[QUEUE] No videos found for channel: %s\n", channel.URL)
		channel.ErrorMessage = "No videos found"
		return 0, 0
	}

	fmt.Printf("[QUEUE] Found %d videos in channel: %s\n", len(videoURLs), channel.FolderName)

	// Step 2: Create channel folder
	channelFolder := filepath.Join(outputDir, channel.FolderName)
	if err := os.MkdirAll(channelFolder, 0755); err != nil {
		fmt.Printf("[QUEUE] Failed to create folder: %v\n", err)
		channel.ErrorMessage = fmt.Sprintf("Failed to create folder: %v", err)
		return 0, len(videoURLs)
	}

	// Step 3: Create progress CSV file
	csvPath := filepath.Join(channelFolder, "progress.csv")
	csvContent := "video_number,url,status,error_message\n"
	for idx, url := range videoURLs {
		escapedUrl := strings.ReplaceAll(url, "\"", "\"\"")
		csvContent += fmt.Sprintf("%d,\"%s\",pending,\n", idx+1, escapedUrl)
	}
	if err := os.WriteFile(csvPath, []byte(csvContent), 0644); err != nil {
		fmt.Printf("[QUEUE] Failed to create progress CSV: %v\n", err)
	}

	// Step 4: Download videos sequentially (not concurrent for sequential mode)
	fmt.Printf("[QUEUE] Starting sequential download for %d videos\n", len(videoURLs))

	for idx, url := range videoURLs {
		// Check if stopped
		if globalQueue.StopRequested.Load() || stopRequested.Load() {
			fmt.Printf("[QUEUE] Stop requested, aborting channel: %s\n", channel.FolderName)
			channel.ErrorMessage = "Stopped by user"
			break
		}

		// Update progress
		wailsruntime.EventsEmit(a.ctx, "video-progress", map[string]interface{}{
			"channelName":   channel.FolderName,
			"channelIndex":  channel.Index,
			"videoIndex":    idx + 1,
			"totalVideos":   len(videoURLs),
			"currentURL":    url,
		})

		// Download video
		err := a.DownloadVideoDirect(url, channelFolder, quality)

		// Update CSV with result
		if err != nil {
			failedCount++
			UpdateProgressCSV(csvPath, url, "failed", err.Error())
			fmt.Printf("[QUEUE] Failed video %d/%d: %s - %v\n", idx+1, len(videoURLs), url, err)
		} else {
			successCount++
			UpdateProgressCSV(csvPath, url, "success", "")
			fmt.Printf("[QUEUE] Success video %d/%d: %s\n", idx+1, len(videoURLs), url)
		}
	}

	// Step 5: Write channel summary log
	WriteChannelLog(channel.URL, outputDir, []map[string]interface{}{
		{"success": successCount, "failed": failedCount, "total": len(videoURLs)},
	})

	return successCount, failedCount
}

// StopSequentialQueue - Signal the queue to stop
func (a *App) StopSequentialQueue() {
	globalQueue.StopRequested.Store(true)
	stopRequested.Store(true)

	// Kill any active downloads
	a.StopAllDownloads()

	fmt.Printf("[QUEUE] Stop signal sent to queue\n")
}

// ShowSystemNotification - Display a system notification (Windows Toast)
func (a *App) ShowSystemNotification(title string, msg string) {
	go func() {
		notification := toast.Notification{
			Title: title,
			Body:  msg,
			AppID: "Batch Video Downloader",
		}
		if err := notification.Push(); err != nil {
			fmt.Printf("[NOTIFICATION] Failed to show notification: %v\n", err)
		}
	}()
}

var (
	activeJobs      = make(map[int]*exec.Cmd)
	jobMutex        sync.Mutex
	activeJobID     int
	stopRequested   atomic.Bool
	sessionCSVPath  string
	stopSignalCh    = make(chan struct{}) // Channel to signal all goroutines to stop
	stopWaitGroup   sync.WaitGroup        // WaitGroup to wait for goroutines to finish
	downloadCtx     context.Context       // Context cho việc cancel tiến trình tải
	cancelDownload  context.CancelFunc     // Hàm hủy context tải
	cancelMutex     sync.Mutex            // Mutex bảo vệ việc gọi cancel
)

func NewApp() *App {
	return &App{}
}

func getYTDLPath() (string, error) {
	// Get the directory where the executable is located
	exePath, err := os.Executable()
	if err != nil {
		return "", err
	}
	appDir := filepath.Dir(exePath)
	appDataDir := GetAppDataDir()
	exeInfo, exeStatErr := os.Stat(exePath)

	// Nếu người dùng tự đặt một bản yt-dlp.exe MỚI HƠN file .exe cạnh app thì ưu tiên dùng bản đó
	localCandidates := []string{
		filepath.Join(appDir, "yt-dlp.exe"),
		filepath.Join(appDir, "bin", "yt-dlp.exe"),
	}
	for _, ytDlpPath := range localCandidates {
		if st, err := os.Stat(ytDlpPath); err == nil {
			if exeStatErr != nil || st.ModTime().After(exeInfo.ModTime()) {
				fmt.Printf("[DEBUG] Found newer local yt-dlp at: %s\n", ytDlpPath)
				return ytDlpPath, nil
			}
		}
	}

	// Ưu tiên giải nén/cập nhật bản yt-dlp.exe mới nhất được nhúng trong app khi nâng cấp version
	if extractedPath, err := extractBundledBinary("yt-dlp.exe"); err == nil && extractedPath != "" {
		fmt.Printf("[DEBUG] Using bundled yt-dlp at: %s\n", extractedPath)
		return extractedPath, nil
	}

	// Fallback về các đường dẫn có sẵn trên máy
	fallbackPaths := []string{
		filepath.Join(appDir, "yt-dlp.exe"),
		filepath.Join(appDir, "bin", "yt-dlp.exe"),
		filepath.Join(appDataDir, "yt-dlp.exe"),
	}
	for _, ytDlpPath := range fallbackPaths {
		if _, err := os.Stat(ytDlpPath); err == nil {
			fmt.Printf("[DEBUG] Found yt-dlp at (fallback): %s\n", ytDlpPath)
			return ytDlpPath, nil
		}
	}

	if p, err := exec.LookPath("yt-dlp.exe"); err == nil {
		return p, nil
	}

	return "", fmt.Errorf("yt-dlp not found. Please ensure yt-dlp.exe is in the same folder as the application: %s", appDir)
}

// runYTDL creates an exec.Cmd with CREATE_NO_WINDOW set so yt-dlp windows don't appear.
func runYTDL(path string, args ...string) *exec.Cmd {
	cmd := exec.Command(path, args...)
	cmd.SysProcAttr = &syscall.SysProcAttr{HideWindow: true}
	return cmd
}

// extractBundledBinary - Extract embedded binary to AppData directory
func extractBundledBinary(binaryName string) (string, error) {
	appDataDir := GetAppDataDir()
	destPath := filepath.Join(appDataDir, binaryName)

	// Read embedded binary first so we can detect version/size upgrades cleanly
	data, err := bundledBinaries.ReadFile("build/bin/" + binaryName)
	if err != nil {
		// If not embedded, fall back to existing extracted file if present
		if _, statErr := os.Stat(destPath); statErr == nil {
			return destPath, nil
		}
		return "", fmt.Errorf("bundled %s not found: %w", binaryName, err)
	}

	// Reuse existing extracted binary ONLY if its byte size matches the newly bundled binary and it works
	if st, statErr := os.Stat(destPath); statErr == nil && st.Size() == int64(len(data)) {
		cmd := exec.Command(destPath, "--version")
		cmd.SysProcAttr = &syscall.SysProcAttr{HideWindow: true}
		if runErr := cmd.Run(); runErr == nil {
			return destPath, nil
		}
	}

	// Write atomically via temp file so updated binaries replace outdated ones safely
	tmpPath := destPath + ".new"
	if err := os.WriteFile(tmpPath, data, 0755); err != nil {
		// If target already exists and works, don't fail startup
		if _, statErr := os.Stat(destPath); statErr == nil {
			return destPath, nil
		}
		return "", fmt.Errorf("failed to write %s: %w", binaryName, err)
	}
	_ = os.Remove(destPath)
	if err := os.Rename(tmpPath, destPath); err != nil {
		_ = os.Remove(tmpPath)
		if _, statErr := os.Stat(destPath); statErr == nil {
			return destPath, nil
		}
		return "", fmt.Errorf("failed to install %s: %w", binaryName, err)
	}

	fmt.Printf("[INFO] Extracted/Updated %s to %s (%d bytes)\n", binaryName, destPath, len(data))
	return destPath, nil
}

func ensureYTDL() error {
	path, err := getYTDLPath()
	if err == nil && path != "" {
		cmd := runYTDL(path, "--version")
		if err := cmd.Run(); err == nil {
			return nil
		}
		return fmt.Errorf("yt-dlp at %s is not working correctly", path)
	}
	return fmt.Errorf("yt-dlp not found. Please place yt-dlp.exe next to the application or add to system PATH")
}

func hasFFmpeg() bool {
	_, err := getFFmpegPath()
	return err == nil
}

func getFFmpegPath() (string, error) {
	exePath, err := os.Executable()
	if err != nil {
		return "", err
	}
	appDir := filepath.Dir(exePath)
	appDataDir := GetAppDataDir()

	// ============================================================
	// ƯU TIÊN CAO NHẤT: ffmpeg.exe cùng thư mục với app
	// ============================================================
	// Search paths for ffmpeg - ưu tiên cùng thư mục với app
	searchPaths := []string{
		filepath.Join(appDir, "ffmpeg.exe"),           // Cùng thư mục với app (ƯU TIÊN CAO NHẤT)
		filepath.Join(appDir, "bin", "ffmpeg.exe"),    // Thư mục bin con
		filepath.Join(appDataDir, "ffmpeg.exe"),       // AppData/MASYS
	}

	for _, ffmpegPath := range searchPaths {
		if _, statErr := os.Stat(ffmpegPath); statErr == nil {
			// Verify it works
			cmd := exec.Command(ffmpegPath, "-version")
			if err := cmd.Run(); err == nil {
				fmt.Printf("[DEBUG] Found ffmpeg at (priority): %s\n", ffmpegPath)
				return ffmpegPath, nil
			}
		}
	}

	// ============================================================
	// FALLBACK: Thử trích xuất từ embedded binary
	// ============================================================
	// Try to extract from bundled binaries
	extractedPath, err := extractBundledBinary("ffmpeg.exe")
	if err == nil && extractedPath != "" {
		fmt.Printf("[DEBUG] Extracted ffmpeg to: %s\n", extractedPath)
		return extractedPath, nil
	}

	return "", fmt.Errorf("ffmpeg not found. Please ensure ffmpeg.exe is in the same folder as the application: %s", appDir)
}

func (a *App) startup(ctx context.Context) {
	a.ctx = ctx

	// Extract bundled binaries on startup (do this asynchronously to not block UI)
	go func() {
		fmt.Printf("[INFO] MASYS Video Downloader starting...\n")

		// Kiểm tra xem đã chọn thư mục Session chưa
		if userSelectedSessionDir == "" {
			fmt.Printf("[INFO] Chưa chọn thư mục lưu Session. Người dùng sẽ tự chọn thủ công.\n")
		} else {
			fmt.Printf("[INFO] Thư mục Session: %s\n", userSelectedSessionDir)
		}

		// Extract yt-dlp if needed
		if ytDlpPath, err := extractBundledBinary("yt-dlp.exe"); err == nil {
			fmt.Printf("[INFO] yt-dlp ready at: %s\n", ytDlpPath)
		} else {
			fmt.Printf("[WARNING] Could not extract yt-dlp: %v\n", err)
		}

		// Extract ffmpeg if needed
		if ffmpegPath, err := extractBundledBinary("ffmpeg.exe"); err == nil {
			fmt.Printf("[INFO] ffmpeg ready at: %s\n", ffmpegPath)
		} else {
			fmt.Printf("[WARNING] Could not extract ffmpeg: %v\n", err)
		}
	}()
}

func (a *App) SelectDirectory() string {
	result, err := wailsruntime.OpenDirectoryDialog(a.ctx, wailsruntime.OpenDialogOptions{
		Title: "Chọn thư mục lưu video",
	})
	if err != nil {
		return ""
	}
	return result
}

func (a *App) GetSettings() map[string]interface{} {
	return map[string]interface{}{
		"quality":    "best",
		"threads":    1,
		"output_dir": "",
	}
}

func (a *App) StartBatchDownload(urls []string, outputDir string, quality string, threads int) []map[string]interface{} {
	fmt.Printf("=== StartBatchDownload called ===\n")

	// Reset stopRequested to allow new batch to start
	stopRequested.Store(false)

	if err := ensureYTDL(); err != nil {
		return []map[string]interface{}{
			{"url": "", "success": false, "error": "Không thể tải yt-dlp: " + err.Error()},
		}
	}

	// Filter valid URLs first
	validURLs := make([]string, 0)
	for _, url := range urls {
		trimmed := strings.TrimSpace(url)
		if trimmed != "" {
			validURLs = append(validURLs, trimmed)
		}
	}

	// Create progress CSV file with ALL URLs at start (pending status)
	csvPath, csvErr := createDownloadProgressCSV(outputDir, validURLs)
	if csvErr != nil {
		fmt.Printf("[WARN] Could not create progress CSV: %v\n", csvErr)
	}
	sessionCSVPath = csvPath // Store globally for stop functionality
	fmt.Printf("[DEBUG] Progress CSV: %s\n", csvPath)

	// Limit concurrent downloads to prevent rate limiting (max 3)
	maxConcurrent := 3
	if threads > 0 && threads < maxConcurrent {
		maxConcurrent = threads
	}

	// Semaphore pattern using buffered channel
	semaphore := make(chan struct{}, maxConcurrent)
	
	// Results channel for collecting download results
	type downloadResult struct {
		url      string
		success  bool
		errorMsg string
	}
	resultsChan := make(chan downloadResult, len(validURLs))
	
	// WaitGroup for goroutines
	var wg sync.WaitGroup

	// Launch concurrent downloads
	for _, url := range validURLs {
		if stopRequested.Load() {
			fmt.Printf("Stop requested, aborting remaining downloads\n")
			break
		}

		wg.Add(1)
		go func(downloadURL string) {
			defer wg.Done()

			// Check stop BEFORE acquiring semaphore
			if stopRequested.Load() {
				resultsChan <- downloadResult{url: downloadURL, success: false, errorMsg: "stopped"}
				return
			}

			// Acquire semaphore (blocks if max concurrent reached)
			semaphore <- struct{}{}
			defer func() { <-semaphore }()

			// === FIX: Check stop AGAIN after acquiring semaphore ===
			// This prevents downloads that were waiting on semaphore when stop was triggered
			if stopRequested.Load() {
				resultsChan <- downloadResult{url: downloadURL, success: false, errorMsg: "stopped"}
				return
			}

			startTime := time.Now()
			fmt.Printf("Downloading: %s\n", downloadURL)

			wailsruntime.EventsEmit(a.ctx, "download-started", map[string]interface{}{
				"url": downloadURL,
			})

			err := a.DownloadVideoWithQuality(downloadURL, outputDir, quality)
			fmt.Printf("Result for %s: err=%v\n", downloadURL, err)

			result := downloadResult{
				url:     downloadURL,
				success: err == nil,
			}
			if err != nil {
				result.errorMsg = err.Error()
			}

			// Update progress CSV with final status
			updateProgressCSV(csvPath, downloadURL, result.success, result.errorMsg, startTime, time.Now())

			resultsChan <- result
			wailsruntime.EventsEmit(a.ctx, "download-completed", map[string]interface{}{
				"url":    downloadURL,
				"success": result.success,
				"error":  result.errorMsg,
			})
		}(url)
	}

	// Wait for all goroutines to complete
	wg.Wait()
	close(resultsChan)

	// Collect results
	results := make([]map[string]interface{}, 0, len(validURLs))
	failedLines := make([]string, 0)
	successCount := 0

	for result := range resultsChan {
		r := map[string]interface{}{
			"url":     result.url,
			"success": result.success,
		}
		if result.errorMsg != "" && result.errorMsg != "stopped" {
			r["error"] = result.errorMsg
			failedLines = append(failedLines, fmt.Sprintf("%s | %s", result.url, result.errorMsg))
		}
		if result.success {
			successCount++
		}
		results = append(results, r)
	}

	// Update progress file if one was loaded
	if currentProgressFile != "" {
		UpdateProgressFileAfterDownload(currentProgressFile, results)
	}

	wailsruntime.EventsEmit(a.ctx, "batch-download-completed", map[string]interface{}{
		"successCount": successCount,
		"totalCount":   len(results),
	})

	if len(failedLines) > 0 && outputDir != "" {
		reportPath, reportErr := writeFailedReport(outputDir, failedLines)
		if reportErr == nil {
			wailsruntime.EventsEmit(a.ctx, "download-failed-report", map[string]interface{}{
				"path":  reportPath,
				"count": len(failedLines),
			})
		}
	}

	fmt.Printf("=== StartBatchDownload done ===\n")
	return results
}

// StartBatchDownloadDirect downloads videos directly to outputDir (no subfolder)
func (a *App) StartBatchDownloadDirect(urls []string, outputDir string, quality string, threads int) []map[string]interface{} {
	fmt.Printf("=== StartBatchDownloadDirect called ===\n")

	stopRequested.Store(false)

	if err := ensureYTDL(); err != nil {
		return []map[string]interface{}{
			{"url": "", "success": false, "error": "Khong the tai yt-dlp: " + err.Error()},
		}
	}

	validURLs := make([]string, 0)
	for _, url := range urls {
		trimmed := strings.TrimSpace(url)
		if trimmed != "" {
			validURLs = append(validURLs, trimmed)
		}
	}

	maxConcurrent := 3
	if threads > 0 && threads < maxConcurrent {
		maxConcurrent = threads
	}

	semaphore := make(chan struct{}, maxConcurrent)

	type downloadResult struct {
		url      string
		success  bool
		errorMsg string
	}
	resultsChan := make(chan downloadResult, len(validURLs))

	var wg sync.WaitGroup

	for _, url := range validURLs {
		if stopRequested.Load() {
			fmt.Printf("Stop requested, aborting remaining downloads\n")
			break
		}

		wg.Add(1)
		go func(downloadURL string) {
			defer wg.Done()

			// Check stop BEFORE acquiring semaphore
			if stopRequested.Load() {
				resultsChan <- downloadResult{url: downloadURL, success: false, errorMsg: "stopped"}
				return
			}

			semaphore <- struct{}{}
			defer func() { <-semaphore }()

			// === FIX: Check stop AGAIN after acquiring semaphore ===
			if stopRequested.Load() {
				resultsChan <- downloadResult{url: downloadURL, success: false, errorMsg: "stopped"}
				return
			}

			fmt.Printf("Downloading direct: %s\n", downloadURL)

			wailsruntime.EventsEmit(a.ctx, "download-started", map[string]interface{}{
				"url": downloadURL,
			})

			err := a.DownloadVideoDirect(downloadURL, outputDir, quality)
			fmt.Printf("Result for %s: err=%v\n", downloadURL, err)

			result := downloadResult{
				url:     downloadURL,
				success: err == nil,
			}
			if err != nil {
				result.errorMsg = err.Error()
			}

			// CRITICAL: Update progress file IMMEDIATELY after each video completes
			if currentProgressFile != "" {
				singleResult := []map[string]interface{}{
					{
						"url":     result.url,
						"success": result.success,
						"error":   result.errorMsg,
					},
				}
				UpdateProgressFileAfterDownload(currentProgressFile, singleResult)
			}

			resultsChan <- result
			wailsruntime.EventsEmit(a.ctx, "download-completed", map[string]interface{}{
				"url":     downloadURL,
				"success": result.success,
				"error":   result.errorMsg,
			})
		}(url)
	}

	wg.Wait()
	close(resultsChan)

	results := make([]map[string]interface{}, 0, len(validURLs))
	for r := range resultsChan {
		results = append(results, map[string]interface{}{
			"url":     r.url,
			"success": r.success,
			"error":   r.errorMsg,
		})
	}

	// Update progress file if one was loaded
	if currentProgressFile != "" {
		UpdateProgressFileAfterDownload(currentProgressFile, results)
	}

	fmt.Printf("=== StartBatchDownloadDirect done ===\n")
	return results
}

// StartBatchDownloadWithProgress downloads videos and updates the specified progress file
func (a *App) StartBatchDownloadWithProgress(urls []string, outputDir string, quality string, threads int, progressFile string) []map[string]interface{} {
	fmt.Printf("=== StartBatchDownloadWithProgress called ===\n")
	fmt.Printf("[DEBUG] Progress file: %s\n", progressFile)

	stopRequested.Store(false)

	if err := ensureYTDL(); err != nil {
		return []map[string]interface{}{
			{"url": "", "success": false, "error": "Khong the tai yt-dlp: " + err.Error()},
		}
	}

	validURLs := make([]string, 0)
	for _, url := range urls {
		trimmed := strings.TrimSpace(url)
		if trimmed != "" {
			validURLs = append(validURLs, trimmed)
		}
	}

	maxConcurrent := 3
	if threads > 0 && threads < maxConcurrent {
		maxConcurrent = threads
	}

	semaphore := make(chan struct{}, maxConcurrent)

	type downloadResult struct {
		url      string
		success  bool
		errorMsg string
	}
	resultsChan := make(chan downloadResult, len(validURLs))

	var wg sync.WaitGroup

	for _, url := range validURLs {
		if stopRequested.Load() {
			fmt.Printf("Stop requested, aborting remaining downloads\n")
			break
		}

		wg.Add(1)
		go func(downloadURL string) {
			defer wg.Done()

			// Check stop BEFORE acquiring semaphore
			if stopRequested.Load() {
				resultsChan <- downloadResult{url: downloadURL, success: false, errorMsg: "stopped"}
				return
			}

			// Create a local stop channel for this goroutine
			localStopCh := make(chan string, 1)
			go func() {
				select {
				case <-stopSignalCh:
					localStopCh <- "stop"
				case <-time.After(5 * time.Second): // Timeout safety
					localStopCh <- "timeout"
				}
			}()

			semaphore <- struct{}{}
			defer func() { <-semaphore }()

			// Check stop AGAIN after acquiring semaphore
			if stopRequested.Load() {
				resultsChan <- downloadResult{url: downloadURL, success: false, errorMsg: "stopped"}
				return
			}

			fmt.Printf("Downloading: %s\n", downloadURL)

			wailsruntime.EventsEmit(a.ctx, "download-started", map[string]interface{}{
				"url": downloadURL,
			})

			// Check if stop was requested while we were waiting for semaphore
			select {
			case signal := <-localStopCh:
				if signal == "stop" || stopRequested.Load() {
					resultsChan <- downloadResult{url: downloadURL, success: false, errorMsg: "stopped"}
					return
				}
			default:
			}

			err := a.DownloadVideoDirect(downloadURL, outputDir, quality)
			fmt.Printf("Result for %s: err=%v\n", downloadURL, err)

			result := downloadResult{
				url:     downloadURL,
				success: err == nil,
			}
			if err != nil {
				result.errorMsg = err.Error()
			}

			// CRITICAL: Update progress file IMMEDIATELY after each video completes
			if currentProgressFile != "" {
				singleResult := []map[string]interface{}{
					{
						"url":     result.url,
						"success": result.success,
						"error":   result.errorMsg,
					},
				}
				UpdateProgressFileAfterDownload(currentProgressFile, singleResult)
			}

			// CRITICAL: Update session CSV IMMEDIATELY after each video completes
			// Bỏ qua video bị stop: không cập nhật session (giữ pending để resume)
			if result.errorMsg == "stopped" {
				fmt.Printf("[SESSION] Video bị dừng '%s', giữ trạng thái pending (không ghi success)\n", result.url)
			} else if result.success {
				if err := updateSessionStatusInternal(result.url, "success", ""); err != nil {
					fmt.Printf("[SESSION] Lỗi update session status: %v\n", err)
				}
			} else {
				if err := updateSessionStatusInternal(result.url, "error", result.errorMsg); err != nil {
					fmt.Printf("[SESSION] Lỗi update session status: %v\n", err)
				}
			}

			resultsChan <- result
			wailsruntime.EventsEmit(a.ctx, "download-completed", map[string]interface{}{
				"url":     downloadURL,
				"success": result.success,
				"error":   result.errorMsg,
			})
		}(url)
	}

	wg.Wait()
	close(resultsChan)

	results := make([]map[string]interface{}, 0, len(validURLs))
	for r := range resultsChan {
		// Nếu stopRequested = true, đổi tất cả thành "stopped"
		// Đây là trường hợp user bấm dừng, không phải lỗi thật
		if stopRequested.Load() && !r.success {
			r.success = true
			r.errorMsg = "stopped"
		}
		results = append(results, map[string]interface{}{
			"url":     r.url,
			"success": r.success,
			"error":   r.errorMsg,
		})
	}

	// Update progress file with the specified path, or use global one as fallback
	progressFileToUse := progressFile
	if progressFileToUse == "" && currentProgressFile != "" {
		progressFileToUse = currentProgressFile
	}

	fmt.Printf("[DEBUG] === UpdateProgressFileAfterDownload ===\n")
	fmt.Printf("[DEBUG] progressFile param: '%s'\n", progressFile)
	fmt.Printf("[DEBUG] currentProgressFile global: '%s'\n", currentProgressFile)
	fmt.Printf("[DEBUG] progressFileToUse: '%s'\n", progressFileToUse)
	fmt.Printf("[DEBUG] Total results: %d\n", len(results))
	for i, r := range results {
		fmt.Printf("[DEBUG] Result[%d]: URL=%s, success=%v\n", i, truncateURL(r["url"].(string)), r["success"])
	}

	if progressFileToUse != "" {
		UpdateProgressFileAfterDownload(progressFileToUse, results)
	} else {
		fmt.Printf("[WARN] progressFileToUse is empty, skipping UpdateProgressFileAfterDownload\n")
	}

	fmt.Printf("[DEBUG] UpdateProgressFileAfterDownload done\n")

	fmt.Printf("=== StartBatchDownloadWithProgress done ===\n")

	// Reset stop state for next batch
	stopRequested.Store(false)
	stopSignalCh = make(chan struct{}) // Recreate the closed channel

	return results
}

func (a *App) GetChannelVideos(channelURL string) []string {
	channelURL = strings.TrimSpace(channelURL)
	if channelURL == "" {
		return []string{}
	}

	if err := ensureYTDL(); err != nil {
		fmt.Printf("GetChannelVideos: ensureYTDL error: %v\n", err)
		return []string{}
	}

	ytDlpPath, err := getYTDLPath()
	if err != nil {
		return []string{}
	}

	fmt.Printf("GetChannelVideos: Fetching from %s\n", channelURL)

	platform := getPlatformName(channelURL)

	// Try multiple methods with retries
	maxRetries := 2
	retryDelay := 3 * time.Second

	// ========== Method 1: Standard flat playlist ==========
	for attempt := 0; attempt <= maxRetries; attempt++ {
		if attempt > 0 {
			fmt.Printf("GetChannelVideos: Retry %d/%d for flat playlist...\n", attempt, maxRetries)
			time.Sleep(retryDelay)
		}

		args := []string{
			"--flat-playlist",
			"--dump-single-json",
			"--no-warnings",
			"--no-check-certificate",
			"--playlist-end", "5000",
		}

		if platform == "TikTok" {
			args = append(args, "--geo-bypass", "--geo-bypass-country", "US")
		}

		args = append(args, channelURL)

		cmd := runYTDL(ytDlpPath, args...)
		output, err := cmd.CombinedOutput()

		if err == nil && len(output) > 0 {
			urls := parsePlaylistOutput(output, platform)
			if len(urls) > 0 {
				fmt.Printf("GetChannelVideos: Got %d videos from flat playlist (attempt %d)\n", len(urls), attempt+1)
				return urls
			}
		}

		if attempt == 0 {
			fmt.Printf("GetChannelVideos: Flat playlist failed: %v\n", err)
		}
	}

	// ========== Method 2: Regular playlist without flat ==========
	for attempt := 0; attempt <= maxRetries; attempt++ {
		if attempt > 0 {
			fmt.Printf("GetChannelVideos: Retry %d/%d for regular playlist...\n", attempt, maxRetries)
			time.Sleep(retryDelay)
		}

		args := []string{
			"--dump-json",
			"--no-warnings",
			"--no-check-certificate",
			"--playlist-end", "5000",
		}

		if platform == "TikTok" {
			args = append(args, "--geo-bypass", "--geo-bypass-country", "US")
		}

		args = append(args, channelURL)

		cmd := runYTDL(ytDlpPath, args...)
		output, err := cmd.CombinedOutput()

		if err == nil && len(output) > 0 {
			urls := parseLineByLineJSON(output, platform)
			if len(urls) > 0 {
				fmt.Printf("GetChannelVideos: Got %d videos from regular playlist (attempt %d)\n", len(urls), attempt+1)
				return urls
			}
		}

		if attempt == 0 {
			fmt.Printf("GetChannelVideos: Regular playlist failed: %v\n", err)
		}
	}

	// ========== Method 3: Single video (not a playlist) ==========
	fmt.Printf("GetChannelVideos: Trying single video mode...\n")
	singleArgs := []string{
		"--dump-single-json",
		"--no-warnings",
		"--no-check-certificate",
		"--no-playlist",
	}
	if platform == "TikTok" {
		singleArgs = append(singleArgs, "--geo-bypass", "--geo-bypass-country", "US")
	}
	singleArgs = append(singleArgs, channelURL)

	var singleCmd *exec.Cmd
	singleCmd = runYTDL(ytDlpPath, singleArgs...)
	singleOutput, singleErr := singleCmd.CombinedOutput()

	if singleErr == nil && len(singleOutput) > 0 {
		var videoInfo map[string]interface{}
		if err := json.Unmarshal(singleOutput, &videoInfo); err == nil {
			if webpageURL, ok := videoInfo["webpage_url"].(string); ok && webpageURL != "" {
				fmt.Printf("GetChannelVideos: Got single video: %s\n", webpageURL)
				return []string{webpageURL}
			}
			// Try to construct URL from ID
			if videoID, ok := videoInfo["id"].(string); ok && videoID != "" {
				var constructedURL string
				switch platform {
				case "YouTube":
					constructedURL = "https://www.youtube.com/watch?v=" + videoID
				case "TikTok":
					constructedURL = "https://www.tiktok.com/@/video/" + videoID
				}
				if constructedURL != "" {
					fmt.Printf("GetChannelVideos: Constructed URL from ID: %s\n", constructedURL)
					return []string{constructedURL}
				}
			}
		}
	}

	// ========== Method 4: Extract with different user agent / cookies ==========
	fmt.Printf("GetChannelVideos: Trying with alternative extraction...\n")
	altArgs := []string{
		"--flat-playlist",
		"--dump-single-json",
		"--no-warnings",
		"--no-check-certificate",
		"--add-header", "User-Agent:Mozilla/5.0 (Windows NT 10.0; Win64; x64) AppleWebKit/537.36",
		"--playlist-end", "5000",
	}
	altArgs = append(altArgs, channelURL)

	var altCmd *exec.Cmd
	altCmd = runYTDL(ytDlpPath, altArgs...)
	altOutput, altErr := altCmd.CombinedOutput()

	if altErr == nil && len(altOutput) > 0 {
		urls := parsePlaylistOutput(altOutput, platform)
		if len(urls) > 0 {
			fmt.Printf("GetChannelVideos: Got %d videos from alternative extraction\n", len(urls))
			return urls
		}
	}

	fmt.Printf("GetChannelVideos: All methods failed for %s\n", channelURL)
	return []string{}
}

// parsePlaylistOutput - Parse flat playlist JSON output
func parsePlaylistOutput(output []byte, platform string) []string {
	type playlistEntry struct {
		URL        string `json:"url"`
		ID         string `json:"id"`
		WebpageURL string `json:"webpage_url"`
	}
	type playlistDump struct {
		Entries []playlistEntry `json:"entries"`
	}

	var data playlistDump
	if err := json.Unmarshal(output, &data); err != nil {
		// Try parsing as array of entries
		var entries []playlistEntry
		if err2 := json.Unmarshal(output, &entries); err2 == nil {
			data.Entries = entries
		} else {
			return []string{}
		}
	}

	if data.Entries == nil {
		return []string{}
	}

	result := make([]string, 0, len(data.Entries))
	seenID := make(map[string]bool)

	for _, entry := range data.Entries {
		if entry.ID == "" {
			continue
		}

		if seenID[entry.ID] {
			continue
		}
		seenID[entry.ID] = true

		candidate := strings.TrimSpace(entry.WebpageURL)
		if candidate == "" {
			candidate = strings.TrimSpace(entry.URL)
		}

		if candidate == "" && entry.ID != "" {
			switch platform {
			case "YouTube":
				candidate = "https://www.youtube.com/watch?v=" + entry.ID
			case "TikTok":
				candidate = "https://www.tiktok.com/@/video/" + entry.ID
			}
		}

		if candidate != "" {
			result = append(result, candidate)
		}
	}

	return deduplicateURLs(result)
}

// parseLineByLineJSON - Parse line-by-line JSON output (yt-dlp default playlist format)
func parseLineByLineJSON(output []byte, platform string) []string {
	lines := strings.Split(string(output), "\n")
	result := make([]string, 0)
	seenID := make(map[string]bool)

	for _, line := range lines {
		line = strings.TrimSpace(line)
		if line == "" {
			continue
		}

		var videoInfo map[string]interface{}
		if err := json.Unmarshal([]byte(line), &videoInfo); err != nil {
			continue
		}

		var url string
		if wu, ok := videoInfo["webpage_url"].(string); ok && wu != "" {
			url = wu
		} else if u, ok := videoInfo["url"].(string); ok && u != "" {
			url = u
		} else if id, ok := videoInfo["id"].(string); ok && id != "" {
			switch platform {
			case "YouTube":
				url = "https://www.youtube.com/watch?v=" + id
			case "TikTok":
				url = "https://www.tiktok.com/@/video/" + id
			}
		}

		if url == "" {
			continue
		}

		// Extract ID for deduplication
		var id string
		if vid, ok := videoInfo["id"].(string); ok {
			id = vid
		}

		if id != "" && seenID[id] {
			continue
		}
		if id != "" {
			seenID[id] = true
		}

		result = append(result, url)
	}

	return deduplicateURLs(result)
}

func deduplicateURLs(urls []string) []string {
	seen := make(map[string]bool)
	result := make([]string, 0)
	for _, url := range urls {
		url = strings.TrimSpace(url)
		if url == "" || seen[url] {
			continue
		}
		seen[url] = true
		result = append(result, url)
	}
	return result
}

func getNextVideoNumber(folderPath string, prefix string) int {
	entries, err := os.ReadDir(folderPath)
	if err != nil {
		return 1
	}

	maxNum := 0
	for _, entry := range entries {
		if entry.IsDir() {
			continue
		}
		name := entry.Name()
		pattern := prefix + "_"
		if strings.HasPrefix(name, pattern) {
			rest := strings.TrimPrefix(name, pattern)
			for i := 0; i < len(rest); i++ {
				if rest[i] >= '0' && rest[i] <= '9' {
					numStr := ""
					for j := i; j < len(rest) && rest[j] >= '0' && rest[j] <= '9'; j++ {
						numStr += string(rest[j])
					}
					if num, err := strconv.Atoi(numStr); err == nil && num > maxNum {
						maxNum = num
					}
					break
				}
			}
		}
	}
	return maxNum + 1
}

func min(a, b int) int {
	if a < b {
		return a
	}
	return b
}

// parseProgress extracts download progress percentage from yt-dlp output
// Returns -1 if no progress info found
func parseProgress(output string, url string) int {
	// yt-dlp progress patterns:
	// [download]  45.5% of ~234.56MiB at  1.23MiB/s ETA 01:23
	// [download]  12.3% of 456.78MiB at    2.34MiB/s ETA 00:45
	// [download] Destination: ...
	// [download] 100%|##########| 123/123 (100%)

	lines := strings.Split(output, "\n")
	for i := len(lines) - 1; i >= 0; i-- {
		line := lines[i]
		if !strings.Contains(line, "[download]") {
			continue
		}

		// Skip destination/filename lines
		if strings.Contains(line, "Destination:") || strings.Contains(line, "Merging") {
			continue
		}

		// Match percentage patterns like "45.5%" or "100%"
		percentPattern := regexp.MustCompile(`(\d+\.?\d*)%`)
		matches := percentPattern.FindStringSubmatch(line)
		if len(matches) > 1 {
			percent, err := strconv.ParseFloat(matches[1], 64)
			if err == nil && percent >= 0 && percent <= 100 {
				return int(percent)
			}
		}
	}

	return -1
}

func extractUsername(url string) string {
	urlLower := strings.ToLower(url)

	// TikTok patterns - check first
	if strings.Contains(urlLower, "tiktok") {
		// Match @username format
		if matches := regexp.MustCompile(`tiktok\.com/@([^/?]+)`).FindStringSubmatch(url); len(matches) > 1 {
			username := matches[1]
			username = strings.TrimPrefix(username, "@")
			username = strings.Split(username, "/")[0]
			username = strings.Split(username, "?")[0]
			return sanitizeFolderName(username)
		}
		// Shortened URL
		if strings.Contains(urlLower, "vm.tiktok.com") || strings.Contains(urlLower, "vt.tiktok.com") {
			return "TikTok_ShortLink"
		}
	}

	patterns := []struct {
		platform string
		regex    *regexp.Regexp
	}{
		{"facebook", regexp.MustCompile(`facebook\.com/([^/?]+)`)},
		{"instagram", regexp.MustCompile(`instagram\.com/([^/?]+)`)},
		{"youtube", regexp.MustCompile(`(?:youtube\.com/@|youtu\.be/)([^/?]+)`)},
		{"twitter", regexp.MustCompile(`(?:twitter\.com|x\.com)/([^/?]+)`)},
	}

	for _, p := range patterns {
		if matches := p.regex.FindStringSubmatch(url); len(matches) > 1 {
			username := matches[1]
			username = strings.TrimPrefix(username, "@")
			username = strings.Split(username, "/")[0]
			username = strings.Split(username, "?")[0]
			return sanitizeFolderName(username)
		}
	}

	if strings.Contains(urlLower, "instagram") {
		re := regexp.MustCompile(`/p/([^/?]+)`)
		if matches := re.FindStringSubmatch(url); len(matches) > 1 {
			return "IG_" + matches[1]
		}
	}

	return "unknown"
}

func sanitizeFolderName(name string) string {
	re := regexp.MustCompile(`[<>:"/\\|?*]`)
	name = re.ReplaceAllString(name, "_")
	if len(name) > 50 {
		name = name[:50]
	}
	return name
}

// sanitizeFileName - Sanitize file name for Windows compatibility
func sanitizeFileName(name string) string {
	re := regexp.MustCompile(`[<>:"/\\|?*]`)
	name = re.ReplaceAllString(name, "_")
	if len(name) > 100 {
		name = name[:100]
	}
	name = strings.TrimSpace(name)
	spaceRegex := regexp.MustCompile(`\s+`)
	name = spaceRegex.ReplaceAllString(name, "_")
	if name == "" || name == "_" {
		name = "unknown"
	}
	return name
}

func getPlatformName(url string) string {
	urlLower := strings.ToLower(url)
	if strings.Contains(urlLower, "facebook") || strings.Contains(urlLower, "fb.com") {
		return "Facebook"
	}
	if strings.Contains(urlLower, "instagram") || strings.Contains(urlLower, "instagr.am") {
		return "Instagram"
	}
	if strings.Contains(urlLower, "tiktok") {
		return "TikTok"
	}
	if strings.Contains(urlLower, "youtube") || strings.Contains(urlLower, "youtu.be") {
		return "YouTube"
	}
	if strings.Contains(urlLower, "twitter") || strings.Contains(urlLower, "x.com") {
		return "Twitter"
	}
	if strings.Contains(urlLower, "vimeo") {
		return "Vimeo"
	}
	return "Video"
}

func killProcessTree(pid int) error {
	if runtime.GOOS == "windows" {
		cmd := exec.Command("taskkill", "/T", "/F", "/PID", fmt.Sprintf("%d", pid))
		return cmd.Run()
	} else {
		return exec.Command("kill", "-9", fmt.Sprintf("-%d", pid)).Run()
	}
}

// ============================================================================
// PRD v1.1: Helper functions cho việc chuẩn hóa Folder/File naming
// ============================================================================

// SanitizeFileName - Loại bỏ các ký tự đặc biệt không hợp lệ trên Windows
func SanitizeFileName(name string) string {
	// Các ký tự không hợp lệ trên Windows: \ / : * ? " < > |
	// Thay thế bằng dấu gạch dưới
	invalidChars := []string{"\\", "/", ":", "*", "?", "\"", "<", ">", "|"}
	result := name
	for _, char := range invalidChars {
		result = strings.ReplaceAll(result, char, "_")
	}

	// Loại bỏ các ký tự control và emoji không mong muốn
	// Giữ lại chữ cái, số, dấu _, -, dấu cách
	result = strings.TrimSpace(result)

	// Giới hạn độ dài (Windows MAX_PATH consideration)
	if len(result) > 200 {
		result = result[:200]
	}

	// Loại bỏ dấu cách thừa ở đầu/cuối
	result = strings.TrimSpace(result)

	// Thay thế nhiều dấu cách liên tiếp bằng 1 dấu cách
	spaceRegex := regexp.MustCompile(`\s+`)
	result = spaceRegex.ReplaceAllString(result, " ")

	return result
}

// ParseChannelInfo - Trích xuất thông tin kênh từ URL
// Format: {User}_{Platform}
func ParseChannelInfo(url string) *ChannelInfo {
	platform := getPlatformName(url)
	platformLower := strings.ToLower(platform)

	var username string

	urlLower := strings.ToLower(url)

	if platformLower == "tiktok" {
		// TikTok: https://www.tiktok.com/@username/video/1234567890
		re := regexp.MustCompile(`tiktok\.com/@([^/]+)`)
		matches := re.FindStringSubmatch(urlLower)
		if len(matches) >= 2 {
			username = matches[1]
		}
	} else if platformLower == "facebook" {
		// Facebook: nhiều format khác nhau
		// https://www.facebook.com/username/videos/...
		// https://www.facebook.com/watch/?v=...
		re := regexp.MustCompile(`facebook\.com/([^/?]+)`)
		matches := re.FindStringSubmatch(urlLower)
		if len(matches) >= 2 {
			username = matches[1]
		} else {
			username = "facebook"
		}
	} else if platformLower == "instagram" {
		// Instagram: https://www.instagram.com/username/
		re := regexp.MustCompile(`instagram\.com/([^/?]+)`)
		matches := re.FindStringSubmatch(urlLower)
		if len(matches) >= 2 {
			username = matches[1]
		}
	} else {
		// Các platform khác
		username = platformLower
	}

	// Sanitize username
	username = SanitizeFileName(username)

	// Tạo folder name: {User}_{Platform}
	folderName := fmt.Sprintf("%s_%s", username, platformLower)

	return &ChannelInfo{
		User:        username,
		Platform:    platformLower,
		FolderName:  folderName,
		URL:         url,
	}
}

// getNextDownloadCounter - Lấy số thứ tự file tiếp theo (thread-safe)
func getNextDownloadCounter() int {
	downloadCounterMu.Lock()
	defer downloadCounterMu.Unlock()
	downloadCounter++
	return downloadCounter
}

// ResetDownloadCounter - Reset counter khi bắt đầu session mới
func ResetDownloadCounter() {
	downloadCounterMu.Lock()
	defer downloadCounterMu.Unlock()
	downloadCounter = 0
}

// GenerateFileName - Tạo tên file chuẩn hóa
// Format: {User}_{Platform}_{Số thứ tự}.{ext}
func GenerateFileName(channelInfo *ChannelInfo, ext string) string {
	counter := getNextDownloadCounter()
	counterStr := strconv.Itoa(counter)

	// Pad số với 0 để có format 01, 02, ... 99, 100
	if counter < 10 {
		counterStr = "0" + counterStr
	}

	fileName := fmt.Sprintf("%s_%s_%s.%s",
		channelInfo.User,
		channelInfo.Platform,
		counterStr,
		ext)

	return SanitizeFileName(fileName)
}

// EnsureChannelFolder - Đảm bảo folder kênh tồn tại
func EnsureChannelFolder(rootDir string, channelInfo *ChannelInfo) (string, error) {
	folderPath := filepath.Join(rootDir, channelInfo.FolderName)
	if err := os.MkdirAll(folderPath, 0755); err != nil {
		return "", fmt.Errorf("khong the tao thu muc %s: %w", folderPath, err)
	}
	return folderPath, nil
}

func (a *App) DownloadVideoWithQuality(url string, outputDir string, quality string) error {
	// === FIX: Check stop immediately at start ===
	if stopRequested.Load() {
		return fmt.Errorf("da dung")
	}

	platform := getPlatformName(url)
	username := extractUsername(url)

	subFolder := fmt.Sprintf("%s_%s", username, platform)
	subFolderPath := filepath.Join(outputDir, subFolder)

	fmt.Printf("[DEBUG] Creating folder: %s\n", subFolderPath)
	if err := os.MkdirAll(subFolderPath, 0755); err != nil {
		return fmt.Errorf("không thể tạo thư mục con: %w", err)
	}

	videoNum := getNextVideoNumber(subFolderPath, subFolder)
	beforeFiles := snapshotFiles(subFolderPath)

	ytDlpPath, err := getYTDLPath()
	if err != nil {
		return fmt.Errorf("không tìm thấy yt-dlp: %w", err)
	}

	// Create download archive file to track downloaded videos
	archiveFile := filepath.Join(subFolderPath, ".download-archive.txt")

	fmt.Printf("[DEBUG] Downloading: %s\n", url)
	fmt.Printf("[DEBUG] Platform: %s\n", platform)
	fmt.Printf("[DEBUG] yt-dlp path: %s\n", ytDlpPath)

	// Build command based on platform
	var cmd *exec.Cmd

	if platform == "TikTok" {
		// Remove query parameters that might cause issues
		cleanURL := url
		if idx := strings.Index(cleanURL, "?"); idx > 0 {
			cleanURL = cleanURL[:idx]
		}
		
		// Use "best" format - it selects the best quality with audio included
		// TikTok formats ending in -1 have audio muxed in
		outputTemplate := subFolder + "_" + fmt.Sprintf("%05d", videoNum) + ".%(ext)s"
		
		cmd = runYTDL(ytDlpPath,
			"--no-check-certificate",
			"--no-playlist",
			"--format", "best",
			"--no-warnings",
			"--download-archive", archiveFile,
			"-P", subFolderPath,
			"-o", outputTemplate,
			cleanURL,
		)
		fmt.Printf("[DEBUG] TikTok download - URL: %s\n", cleanURL)
	} else if platform == "Facebook" || platform == "Instagram" {
		// Use simple string concatenation to preserve %(ext)s for yt-dlp
		outputTemplate := subFolder + "_" + fmt.Sprintf("%05d", videoNum) + ".%(ext)s"
		// Simple format for these platforms
		cmd = runYTDL(ytDlpPath,
			"--no-check-certificate",
			"--no-playlist",
			"-f", "best",
			"--no-warnings",
			"--download-archive", archiveFile,
			"-P", subFolderPath,
			"-o", outputTemplate,
			url,
		)
	} else {
		// Use simple string concatenation to preserve %(ext)s for yt-dlp
		outputTemplate := subFolder + "_" + fmt.Sprintf("%05d", videoNum) + ".%(ext)s"
		// YouTube and other platforms
		cmd = runYTDL(ytDlpPath,
			"--no-check-certificate",
			"--no-playlist",
			"-f", "bestvideo+bestaudio/best",
			"--merge-output-format", "mp4",
			"--no-warnings",
			"--download-archive", archiveFile,
			"-P", subFolderPath,
			"-o", outputTemplate,
			url,
		)
	}

	// Set process group for Windows - hide console window
	cmd.SysProcAttr = &syscall.SysProcAttr{
		CreationFlags: syscall.CREATE_NEW_PROCESS_GROUP | 0x08000000, // CREATE_NO_WINDOW = 0x08000000
	}

	// Capture stdout for progress parsing
	var stdoutBuffer bytes.Buffer
	cmd.Stdout = &stdoutBuffer

	// Capture stderr for error reporting
	var stderrBuffer bytes.Buffer
	cmd.Stderr = &stderrBuffer

	jobMutex.Lock()
	jobID := activeJobID
	activeJobID++
	activeJobs[jobID] = cmd
	jobMutex.Unlock()

	// Channel to signal progress goroutine to stop
	stopProgress := make(chan struct{})

	fmt.Printf("[DEBUG] Starting yt-dlp process...\n")
	if err := cmd.Start(); err != nil {
		close(stopProgress) // Close channel on error
		jobMutex.Lock()
		delete(activeJobs, jobID)
		jobMutex.Unlock()
		return fmt.Errorf("lỗi khởi chạy yt-dlp: %w", err)
	}

	fmt.Printf("[DEBUG] Process started with PID: %d\n", cmd.Process.Pid)

	// Start progress monitoring in background
	go func() {
		ticker := time.NewTicker(500 * time.Millisecond)
		defer ticker.Stop()

		lastProgress := -1
		for {
			select {
			case <-ticker.C:
				// Check if process is still running or stop requested
				if stopRequested.Load() {
					return
				}
				processState := cmd.ProcessState
				if processState != nil && processState.Exited() {
					return
				}

				// Parse progress from stdout
				output := stdoutBuffer.String()
				progress := parseProgress(output, url)
				if progress > lastProgress && progress >= 0 {
					lastProgress = progress
					wailsruntime.EventsEmit(a.ctx, "download-progress", map[string]interface{}{
						"url":      url,
						"progress": progress,
					})
				}
			case <-stopProgress:
				return
			}
		}
	}()

	// Wait for process to complete or stop requested
	go func() {
		for {
			// === FIX: Check stop more frequently (100ms instead of 500ms) ===
			if stopRequested.Load() {
				fmt.Printf("[DEBUG] Stop requested, killing process %d\n", cmd.Process.Pid)
				killProcessTree(cmd.Process.Pid)
				return
			}
			time.Sleep(100 * time.Millisecond)
		}
	}()

	err = cmd.Wait()

	// Signal progress goroutine to stop
	close(stopProgress)

	// === FIX: Delete files created during this download session (not in beforeFiles) ===
	if stopRequested.Load() {
		fmt.Printf("[DEBUG] Download was stopped by user, cleaning up files...\n")
		entries, _ := os.ReadDir(subFolderPath)
		for _, e := range entries {
			if e.IsDir() {
				continue
			}
			partialPath := filepath.Join(subFolderPath, e.Name())
			// Check if this file existed before download started
			if _, existedBefore := beforeFiles[partialPath]; !existedBefore {
				os.Remove(partialPath)
				fmt.Printf("[DEBUG] Deleted new file: %s\n", e.Name())
			}
		}
		return fmt.Errorf("da dung")
	}

	// Get stderr content
	stderrContent := stderrBuffer.String()

	fmt.Printf("[DEBUG] yt-dlp exit error: %v\n", err)
	if stderrContent != "" {
		fmt.Printf("[DEBUG] yt-dlp stderr:\n%s\n", stderrContent)
	}

	jobMutex.Lock()
	delete(activeJobs, jobID)
	jobMutex.Unlock()

	// Check what files exist
	fmt.Printf("[DEBUG] Checking folder: %s\n", subFolderPath)
	entries, _ := os.ReadDir(subFolderPath)
	for _, e := range entries {
		info, _ := e.Info()
		fmt.Printf("[DEBUG] Found: %s (size: %d bytes)\n", e.Name(), info.Size())
	}

	// IMPORTANT: Check if video file was actually downloaded BEFORE checking error
	// yt-dlp often outputs warnings to stderr even on successful downloads
	videoPath, validateErr := detectDownloadedVideo(subFolderPath, beforeFiles)
	if validateErr == nil && videoPath != "" {
		// Video was downloaded successfully despite the error!
		fmt.Printf("[SUCCESS] Video downloaded successfully: %s (error was just a warning)\n", videoPath)
		return nil
	}

	if err != nil {
		errMsg := err.Error()

		// Provide user-friendly error messages based on stderr
		lowerStderr := strings.ToLower(stderrContent)
		lowerMsg := strings.ToLower(errMsg)

		if platform == "TikTok" {
			if strings.Contains(lowerStderr, "sign") || strings.Contains(lowerMsg, "sign") {
				return fmt.Errorf("TikTok yêu cầu xác thực. Vui lòng thử video khác hoặc cập nhật yt-dlp")
			}
			if strings.Contains(lowerStderr, "video unavailable") || strings.Contains(lowerStderr, "not found") {
				return fmt.Errorf("Video TikTok không khả dụng hoặc đã bị xóa. Thử video khác")
			}
			if strings.Contains(lowerStderr, "403") || strings.Contains(lowerStderr, "forbidden") {
				return fmt.Errorf("TikTok chặn truy cập (HTTP 403). Thử video khác")
			}
			if strings.Contains(lowerStderr, "404") || strings.Contains(lowerStderr, "not found") {
				return fmt.Errorf("Video TikTok không tồn tại (HTTP 404). Thử video khác")
			}
			if strings.Contains(lowerStderr, "unable to extract") {
				return fmt.Errorf("Không thể lấy video TikTok. Video có thể riêng tư hoặc đã xóa")
			}
			if strings.Contains(lowerStderr, "network") || strings.Contains(lowerStderr, "connection") {
				return fmt.Errorf("Lỗi kết nối mạng. Vui lòng kiểm tra internet")
			}
			if strings.Contains(lowerStderr, "is not a valid url") || strings.Contains(lowerStderr, "invalid url") {
				return fmt.Errorf("Link TikTok không hợp lệ. Vui lòng kiểm tra lại link video")
			}
			// Video exists but blocked by TikTok - recommend trying another video
			if strings.Contains(lowerStderr, "rate limit") || strings.Contains(lowerStderr, "try again later") {
				return fmt.Errorf("TikTok giới hạn truy cập. Chờ vài phút rồi thử lại, hoặc thử video khác")
			}
		}

		if platform == "Facebook" {
			if strings.Contains(lowerStderr, "login") || strings.Contains(lowerStderr, "signup") {
				return fmt.Errorf("Video Facebook yêu cầu đăng nhập")
			}
			if strings.Contains(lowerStderr, "deleted") || strings.Contains(lowerStderr, "removed") {
				return fmt.Errorf("Video Facebook đã bị xóa")
			}
		}

		if platform == "Instagram" {
			if strings.Contains(lowerStderr, "login") || strings.Contains(lowerStderr, "signup") {
				return fmt.Errorf("Video Instagram yêu cầu đăng nhập")
			}
			if strings.Contains(lowerStderr, "not found") {
				return fmt.Errorf("Video Instagram không tìm thấy")
			}
		}

		// If no specific error match, return stderr content
		if stderrContent != "" {
			// Truncate long error messages
			errPreview := strings.TrimSpace(stderrContent)
			if len(errPreview) > 300 {
				errPreview = errPreview[:300] + "..."
			}
			return fmt.Errorf("Lỗi: %s", errPreview)
		}

		return fmt.Errorf("Lỗi tải: %s", errMsg)
	}

	// IMPORTANT: Check if video file was actually downloaded BEFORE checking error
	// yt-dlp often outputs warnings to stderr even on successful downloads
	var checkErr error
	videoPath, checkErr = detectDownloadedVideo(subFolderPath, beforeFiles)
	if checkErr == nil && videoPath != "" {
		// Video was downloaded successfully despite the error!
		fmt.Printf("[SUCCESS] Video downloaded successfully: %s\n", videoPath)
		return nil
	}

	// If we get here, the download really failed
	return fmt.Errorf("khong tim thay video sau khi tai")
}

// DownloadVideoDirect downloads video directly to outputDir (no subfolder creation)
var (
	ytJSRuntimeOnce sync.Once
	ytJSRuntimeArgs []string
	reYouTubeID     = regexp.MustCompile(`(?:v=|youtu\.be/|shorts/)([A-Za-z0-9_-]{11})`)
)

func detectYTDLPJSRuntimeArgs() []string {
	ytJSRuntimeOnce.Do(func() {
		if p, err := exec.LookPath("deno.exe"); err == nil && p != "" {
			ytJSRuntimeArgs = []string{"--js-runtimes", "deno:" + p}
			return
		}
		if p, err := exec.LookPath("deno"); err == nil && p != "" {
			ytJSRuntimeArgs = []string{"--js-runtimes", "deno:" + p}
			return
		}
		if p, err := exec.LookPath("node.exe"); err == nil && p != "" {
			ytJSRuntimeArgs = []string{"--js-runtimes", "node:" + p}
			return
		}
		if p, err := exec.LookPath("node"); err == nil && p != "" {
			ytJSRuntimeArgs = []string{"--js-runtimes", "node:" + p}
			return
		}
		defaultNode := `C:\Program Files\nodejs\node.exe`
		if _, err := os.Stat(defaultNode); err == nil {
			ytJSRuntimeArgs = []string{"--js-runtimes", "node:" + defaultNode}
		}
	})
	return ytJSRuntimeArgs
}

// youtubeSortForQuality uses yt-dlp's "res" (= min(width, height)) so both horizontal 16:9
// and vertical 9:16 Shorts respect the chosen quality accurately while preferring native mp4/m4a.
func youtubeSortForQuality(quality string) string {
	switch strings.ToLower(strings.TrimSpace(quality)) {
	case "480p":
		return "res:480,ext:mp4:m4a"
	case "720p":
		return "res:720,ext:mp4:m4a"
	case "1080p":
		return "res:1080,ext:mp4:m4a"
	default:
		return "ext:mp4:m4a"
	}
}

func extractYouTubeIDFromURL(rawURL string) string {
	m := reYouTubeID.FindStringSubmatch(rawURL)
	if len(m) == 2 {
		return m[1]
	}
	return ""
}

func hasFileWithVideoID(dir, videoID string) bool {
	if videoID == "" {
		return false
	}
	marker := "[" + videoID + "]"
	entries, err := os.ReadDir(dir)
	if err != nil {
		return false
	}
	for _, e := range entries {
		if e.IsDir() {
			continue
		}
		name := e.Name()
		lower := strings.ToLower(name)
		if strings.HasSuffix(lower, ".part") || strings.HasSuffix(lower, ".ytdl") || strings.HasSuffix(lower, ".tmp") {
			continue
		}
		if strings.Contains(name, marker) {
			if info, err := e.Info(); err == nil && info.Size() > 1024 {
				return true
			}
		}
	}
	return false
}

func extractYTDLPErrorMessage(stderr string) string {
	lower := strings.ToLower(stderr)
	switch {
	case strings.Contains(lower, "no space left on device"):
		return "Ổ đĩa đích đã đầy (No space left on device)"
	case strings.Contains(lower, "http error 429") || strings.Contains(lower, "too many requests"):
		return "YouTube giới hạn tốc độ (HTTP 429)"
	case strings.Contains(lower, "http error 403") || strings.Contains(lower, "forbidden"):
		return "Bị chặn truy cập tạm thời (HTTP 403)"
	case strings.Contains(lower, "private video"):
		return "Video riêng tư (Private)"
	case strings.Contains(lower, "video unavailable") || strings.Contains(lower, "has been removed"):
		return "Video không khả dụng hoặc đã bị xóa"
	case strings.Contains(lower, "members-only") || strings.Contains(lower, "join this channel"):
		return "Video dành riêng cho hội viên"
	case strings.Contains(lower, "sign in to confirm your age"):
		return "Video giới hạn độ tuổi (cần gắn cookies.txt)"
	case strings.Contains(lower, "not a bot") || strings.Contains(lower, "confirm you"):
		return "YouTube yêu cầu xác minh chống bot (hãy gắn file cookies.txt hoặc đổi IP / nghỉ một lúc)"
	}

	lines := strings.Split(stderr, "\n")
	for i := len(lines) - 1; i >= 0; i-- {
		line := strings.TrimSpace(lines[i])
		if strings.HasPrefix(line, "ERROR:") {
			line = strings.TrimSpace(strings.TrimPrefix(line, "ERROR:"))
			return truncateString(line, 160)
		}
	}
	trimmed := strings.TrimSpace(stderr)
	if trimmed != "" {
		return truncateString(trimmed, 160)
	}
	return "Lỗi yt-dlp không xác định"
}

func isPermanentYTDLPError(stderr string) bool {
	lower := strings.ToLower(stderr)
	permanentHints := []string{
		"private video",
		"video unavailable",
		"has been removed",
		"members-only",
		"join this channel",
		"copyright claim",
		"terminated",
		"sign in to confirm your age",
		"not a bot",
		"no space left on device",
		"unsupported url",
	}
	for _, h := range permanentHints {
		if strings.Contains(lower, h) {
			return true
		}
	}
	return false
}

func sleepWithStopCheck(d time.Duration) bool {
	deadline := time.Now().Add(d)
	for time.Now().Before(deadline) {
		if stopRequested.Load() {
			return false
		}
		time.Sleep(200 * time.Millisecond)
	}
	return !stopRequested.Load()
}

func (a *App) DownloadVideoDirect(url string, outputDir string, quality string) error {
	// Check stop immediately at start
	if stopRequested.Load() {
		return fmt.Errorf("da dung")
	}

	platform := getPlatformName(url)

	// Download directly to outputDir — NO subfolder creation
	fmt.Printf("[DEBUG] DownloadVideoDirect to: %s (quality=%s)\n", outputDir, quality)
	if err := os.MkdirAll(outputDir, 0755); err != nil {
		return fmt.Errorf("khong the tao thu muc: %w", err)
	}

	ytDlpPath, err := getYTDLPath()
	if err != nil {
		return fmt.Errorf("khong tim thay yt-dlp: %w", err)
	}
	ffmpegPath, _ := getFFmpegPath()

	videoID := extractYouTubeIDFromURL(url)
	const maxAttempts = 3
	var lastErrMsg string

	for attempt := 1; attempt <= maxAttempts; attempt++ {
		if stopRequested.Load() {
			return fmt.Errorf("da dung")
		}
		if attempt > 1 {
			backoff := time.Duration(attempt*2) * time.Second
			fmt.Printf("[RETRY] Attempt %d/%d for %s after %v...\n", attempt, maxAttempts, truncateURL(url), backoff)
			if !sleepWithStopCheck(backoff) {
				return fmt.Errorf("da dung")
			}
		}

		// Snapshot files before this attempt
		beforeFiles := snapshotFiles(outputDir)

		// Per-attempt timeout so a hung connection never blocks a worker forever
		ctx, cancel := context.WithTimeout(context.Background(), 6*time.Minute)

		// Keep backward compatibility with StopDownload() while activeJobs kills all concurrent PIDs
		cancelMutex.Lock()
		cancelDownload = cancel
		cancelMutex.Unlock()

		args := []string{
			"--no-check-certificate",
			"--no-playlist",
			"--no-warnings",
			"--retries", "5",
			"--fragment-retries", "5",
			"--retry-sleep", "http:exp=2:20",
			"--sleep-requests", "0.75",
			"--socket-timeout", "30",
			"--windows-filenames",
			"--trim-filenames", "120",
			"-P", outputDir,
			"-o", "%(title).100B [%(id)s].%(ext)s",
		}
		if ffmpegPath != "" {
			args = append(args, "--ffmpeg-location", filepath.Dir(ffmpegPath))
		}
		if cookiesFile := getActiveCookiesFile(); cookiesFile != "" {
			args = append(args, "--cookies", cookiesFile)
		}

		targetURL := url
		if platform == "TikTok" {
			if idx := strings.Index(targetURL, "?"); idx > 0 {
				targetURL = targetURL[:idx]
			}
			args = append(args, "--format", "best")
		} else if platform == "Facebook" || platform == "Instagram" {
			args = append(args, "-f", "best")
		} else {
			// YouTube & other platforms: enable JS runtime if available + respect quality selector
			args = append(args, detectYTDLPJSRuntimeArgs()...)
			if attempt >= 2 {
				args = append(args, "--extractor-args", "youtube:player_client=android_vr,tv_simply,web")
			}
			args = append(args,
				"-f", "bv*+ba/b",
				"-S", youtubeSortForQuality(quality),
				"--merge-output-format", "mp4",
			)
		}
		args = append(args, targetURL)

		cmd := exec.CommandContext(ctx, ytDlpPath, args...)
		cmd.SysProcAttr = &syscall.SysProcAttr{
			CreationFlags: syscall.CREATE_NEW_PROCESS_GROUP | 0x08000000,
		}

		var stdout bytes.Buffer
		var stderr bytes.Buffer
		cmd.Stdout = &stdout
		cmd.Stderr = &stderr

		// Add to active jobs for stop functionality
		jobMutex.Lock()
		jobID := activeJobID
		activeJobID++
		activeJobs[jobID] = cmd
		jobMutex.Unlock()

		if startErr := cmd.Start(); startErr != nil {
			cancel()
			jobMutex.Lock()
			delete(activeJobs, jobID)
			jobMutex.Unlock()
			lastErrMsg = fmt.Sprintf("Lỗi khởi chạy yt-dlp: %v", startErr)
			continue
		}

		pid := cmd.Process.Pid
		fmt.Printf("[DEBUG] Process started with PID: %d (attempt %d/%d)\n", pid, attempt, maxAttempts)

		stopCh := make(chan bool, 1)
		stopped := atomic.Bool{}
		go func() {
			ticker := time.NewTicker(100 * time.Millisecond)
			defer ticker.Stop()
			for {
				select {
				case <-stopCh:
					return
				case <-stopSignalCh:
					stopped.Store(true)
					killProcessTree(pid)
					return
				case <-ticker.C:
					if stopRequested.Load() {
						stopped.Store(true)
						killProcessTree(pid)
						return
					}
				}
			}
		}()

		waitErr := cmd.Wait()
		select {
		case stopCh <- true:
		default:
		}
		cancel()

		jobMutex.Lock()
		delete(activeJobs, jobID)
		jobMutex.Unlock()

		// User actively pressed stop
		if stopped.Load() || stopRequested.Load() {
			cleanupNewFiles(outputDir, beforeFiles)
			return fmt.Errorf("da dung")
		}
		if errors.Is(ctx.Err(), context.DeadlineExceeded) {
			cleanupNewFiles(outputDir, beforeFiles)
			lastErrMsg = "Hết thời gian chờ tải video (timeout 6 phút)"
			continue
		}

		stdoutContent := strings.TrimSpace(stdout.String())
		stderrContent := strings.TrimSpace(stderr.String())
		combinedLower := strings.ToLower(stdoutContent + "\n" + stderrContent)

		// Treat already-downloaded videos as success (fixes false "Khong co file moi tao ra" error)
		if strings.Contains(combinedLower, "has already been downloaded") ||
			strings.Contains(combinedLower, "already been downloaded") ||
			strings.Contains(combinedLower, "video is already registered") {
			fmt.Printf("[INFO] Video already exists on disk: %s\n", url)
			return nil
		}

		if waitErr != nil || (cmd.ProcessState != nil && cmd.ProcessState.ExitCode() != 0) {
			lastErrMsg = extractYTDLPErrorMessage(stderrContent)
			fmt.Printf("[DEBUG] yt-dlp failed (attempt %d/%d): %s\n", attempt, maxAttempts, lastErrMsg)
			if isPermanentYTDLPError(stderrContent) {
				break
			}
			continue
		}

		// Verify file exists (either newly created or matching [videoID] in outputDir)
		afterFiles := snapshotFiles(outputDir)
		newFileCount := 0
		for path := range afterFiles {
			if _, existed := beforeFiles[path]; !existed {
				newFileCount++
			}
		}
		if newFileCount > 0 || hasFileWithVideoID(outputDir, videoID) {
			fmt.Printf("[SUCCESS] Downloaded: %s (attempt %d, newFiles=%d)\n", url, attempt, newFileCount)
			return nil
		}

		lastErrMsg = "Không tạo được file video đầu ra"
	}

	SaveFailedLink(url, outputDir)
	if lastErrMsg == "" {
		lastErrMsg = "Lỗi tải video"
	}
	return fmt.Errorf("%s", lastErrMsg)
}

// cleanupNewFiles removes files created during a failed download
func cleanupNewFiles(outputDir string, beforeFiles map[string]time.Time) {
	entries, err := os.ReadDir(outputDir)
	if err != nil {
		return
	}
	for _, e := range entries {
		if e.IsDir() {
			continue
		}
		partialPath := filepath.Join(outputDir, e.Name())
		if _, existedBefore := beforeFiles[partialPath]; !existedBefore && !strings.HasPrefix(e.Name(), ".") {
			os.Remove(partialPath)
			fmt.Printf("[DEBUG] Cleaned up: %s\n", e.Name())
		}
	}
}

// SaveFailedLink saves a failed/stopped URL to a text file for retry
func SaveFailedLink(url string, outputDir string) error {
	failedFile := filepath.Join(outputDir, "failed-links.txt")

	// Check if URL already in file
	if data, err := os.ReadFile(failedFile); err == nil {
		if strings.Contains(string(data), url) {
			return nil // Already recorded
		}
	}

	// Append to file
	file, err := os.OpenFile(failedFile, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0644)
	if err != nil {
		return err
	}
	defer file.Close()

	_, err = file.WriteString(url + "\n")
	return err
}

// StopDownload - Hủy tiến trình tải bằng Context Cancellation
func (a *App) StopDownload() {
	cancelMutex.Lock()
	defer cancelMutex.Unlock()

	if cancelDownload != nil {
		log.Println("Đã gửi tín hiệu HỦY tiến trình tải!")
		cancelDownload()
		cancelDownload = nil
	} else {
		log.Println("Không có tiến trình tải nào đang chạy để hủy")
	}

	// Gọi thêm StopAllDownloads để kill các process
	a.StopAllDownloads()
}

func (a *App) StopAllDownloads() int {
	stopRequested.Store(true)

	// Close the stop signal channel to notify all waiting goroutines
	select {
	case <-stopSignalCh:
		// Channel already closed
	default:
		close(stopSignalCh)
	}

	fmt.Printf("[DEBUG] StopAllDownloads called - stopRequested set to TRUE, signal sent\n")

	count := 0

	// Kill all active jobs immediately
	jobMutex.Lock()
	for id, cmd := range activeJobs {
		if cmd.Process != nil {
			pid := cmd.Process.Pid
			fmt.Printf("[DEBUG] Stopping job %d with PID %d\n", id, pid)
			if err := killProcessTree(pid); err != nil {
				fmt.Printf("[DEBUG] Kill error for PID %d: %v\n", pid, err)
			} else {
				count++
			}
		}
		delete(activeJobs, id)
	}
	jobMutex.Unlock()

	// Also try to kill any yt-dlp processes
	fmt.Printf("[DEBUG] Searching for yt-dlp processes...\n")
	if runtime.GOOS == "windows" {
		exec.Command("taskkill", "/F", "/IM", "yt-dlp.exe").Run()
	}

	// Wait a brief moment for goroutines to acknowledge the stop
	time.Sleep(200 * time.Millisecond)

	fmt.Printf("[DEBUG] Stopped %d downloads\n", count)
	return count
}

func (a *App) GetActiveJobs() []int {
	jobMutex.Lock()
	defer jobMutex.Unlock()

	ids := make([]int, 0, len(activeJobs))
	for id := range activeJobs {
		ids = append(ids, id)
	}
	return ids
}

// WriteChannelDownloadLog creates a log file for channel download results
func (a *App) WriteChannelDownloadLog(channelURL string, outputDir string, results []map[string]interface{}) string {
	logPath, err := WriteChannelLog(channelURL, outputDir, results)
	if err != nil {
		fmt.Printf("Error writing channel log: %v\n", err)
		return ""
	}
	return logPath
}

// ReadFailedFromChannelLog reads failed URLs from a channel log file
func (a *App) ReadFailedFromChannelLog(logPath string) []string {
	urls, err := ReadChannelLog(logPath)
	if err != nil {
		fmt.Printf("Error reading channel log: %v\n", err)
		return []string{}
	}
	return urls
}

// GetSessionCSVPath returns the current session CSV path
func (a *App) GetSessionCSVPath() string {
	return sessionCSVPath
}

// ImportCSVForRetry opens a file dialog to select progress file and retry failed downloads
func (a *App) ImportCSVForRetry(csvPath string, outputDir string, quality string) []map[string]interface{} {
	if csvPath == "" {
		return []map[string]interface{}{
			{"url": "", "success": false, "error": "Vui long chon file progress"},
		}
	}
	return a.RetryFromProgressFile(csvPath, outputDir, quality)
}

// OpenCSVFileDialog opens a file dialog to select progress file and returns the path
func (a *App) OpenCSVFileDialog() string {
	filePath, err := wailsruntime.OpenFileDialog(a.ctx, wailsruntime.OpenDialogOptions{
		Title:           "Chon file progress",
		Filters:         []wailsruntime.FileFilter{{DisplayName: "Text Files", Pattern: "*.txt"}},
	})
	if err != nil || filePath == "" {
		fmt.Printf("[DEBUG] Dialog cancelled or error: %v\n", err)
		return ""
	}
	fmt.Printf("[DEBUG] Selected CSV file: %s\n", filePath)
	return filePath
}

func snapshotFiles(dir string) map[string]time.Time {
	result := make(map[string]time.Time)
	snapshotFilesRecursive(dir, result)
	return result
}

func snapshotFilesRecursive(dir string, result map[string]time.Time) {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return
	}
	for _, entry := range entries {
		fullPath := filepath.Join(dir, entry.Name())
		if entry.IsDir() {
			snapshotFilesRecursive(fullPath, result)
			continue
		}
		info, infoErr := entry.Info()
		if infoErr != nil {
			continue
		}
		result[fullPath] = info.ModTime()
	}
}

func isVideoExt(path string) bool {
	ext := strings.ToLower(filepath.Ext(path))
	videoExt := map[string]bool{
		".mp4":  true,
		".mkv":  true,
		".webm": true,
		".mov":  true,
		".flv":  true,
		".avi":  true,
		".m4v":  true,
		".3gp":  true,
		".ts":   true,
	}
	if videoExt[ext] {
		return true
	}
	if strings.HasPrefix(ext, ".f") {
		baseExt := ext[2:]
		if len(baseExt) >= 1 {
			rest := baseExt[1:]
			for _, ve := range []string{".mp4", ".mkv", ".webm", ".ts", ".m4v"} {
				if strings.HasSuffix(rest, ve) {
					return true
				}
			}
		}
	}
	return false
}

func detectDownloadedVideo(searchDir string, before map[string]time.Time) (string, error) {
	time.Sleep(500 * time.Millisecond)

	// First, clean up corrupted files with unresolved %(ext)s
	corruptedWalker := func(path string, info os.FileInfo, err error) error {
		if err != nil || info.IsDir() {
			return nil
		}
		if strings.Contains(info.Name(), "%(ext)s") || strings.Contains(info.Name(), "%(id)s") {
			fmt.Printf("[CLEANUP] Deleting corrupted file: %s\n", info.Name())
			os.Remove(path)
		}
		return nil
	}
	filepath.Walk(searchDir, corruptedWalker)

	var allFiles []string

	walker := func(path string, info os.FileInfo, err error) error {
		if err != nil {
			return nil
		}
		if !info.IsDir() {
			// Skip corrupted files
			if strings.Contains(info.Name(), "%(ext)s") || strings.Contains(info.Name(), "%(id)s") {
				return nil
			}
			allFiles = append(allFiles, path)
		}
		return nil
	}
	filepath.Walk(searchDir, walker)

	type candidate struct {
		path    string
		size    int64
		modTime time.Time
	}
	candidates := make([]candidate, 0)

	for _, fullPath := range allFiles {
		if !isVideoExt(fullPath) {
			continue
		}

		info, err := os.Stat(fullPath)
		if err != nil {
			continue
		}

		oldTime, existed := before[fullPath]
		isNew := !existed || info.ModTime().After(oldTime)

		if existed && !isNew {
			oldInfo, _ := os.Stat(fullPath)
			if oldInfo != nil && info.Size() != oldInfo.Size() && info.Size() > 1024*1024 {
				isNew = true
			}
		}

		if isNew {
			candidates = append(candidates, candidate{
				path:    fullPath,
				size:    info.Size(),
				modTime: info.ModTime(),
			})
		}
	}

	if len(candidates) == 0 {
		for _, fullPath := range allFiles {
			if !isVideoExt(fullPath) {
				continue
			}
			info, err := os.Stat(fullPath)
			if err != nil {
				continue
			}
			if info.Size() < 100*1024 {
				continue
			}
			candidates = append(candidates, candidate{
				path:    fullPath,
				size:    info.Size(),
				modTime: info.ModTime(),
			})
		}
	}

	if len(candidates) == 0 {
		return "", fmt.Errorf("tải lỗi: không tìm thấy file video nào")
	}

	sort.Slice(candidates, func(i, j int) bool {
		if candidates[i].size != candidates[j].size {
			return candidates[i].size > candidates[j].size
		}
		return candidates[i].modTime.After(candidates[j].modTime)
	})

	return candidates[0].path, nil
}

func writeFailedReport(outputDir string, lines []string) (string, error) {
	if len(lines) == 0 {
		return "", nil
	}
	filename := fmt.Sprintf("failed_downloads_%s.txt", time.Now().Format("20060102_150405"))
	reportPath := filepath.Join(outputDir, filename)
	content := strings.Join(lines, "\n") + "\n"
	if err := os.WriteFile(reportPath, []byte(content), 0644); err != nil {
		return "", err
	}
	return reportPath, nil
}

// createDownloadProgressCSV creates a CSV file to track download progress
// All URLs are written immediately with "pending" status
func createDownloadProgressCSV(outputDir string, urls []string) (string, error) {
	filename := fmt.Sprintf("download_progress_%s.csv", time.Now().Format("20060102_150405"))
	csvPath := filepath.Join(outputDir, filename)

	var content strings.Builder
	content.WriteString("url,status,error,start_time,end_time\n")

	for _, url := range urls {
		escapedURL := strings.ReplaceAll(url, ",", ";")
		content.WriteString(fmt.Sprintf("%s,pending,,\n", escapedURL))
	}

	if err := os.WriteFile(csvPath, []byte(content.String()), 0644); err != nil {
		return "", err
	}
	return csvPath, nil
}

// updateProgressCSV updates a pending URL's status to success or failed
func updateProgressCSV(csvPath string, url string, success bool, errMsg string, startTime, endTime time.Time) error {
	if csvPath == "" {
		return nil
	}

	// Read current file
	data, err := os.ReadFile(csvPath)
	if err != nil {
		return err
	}

	lines := strings.Split(string(data), "\n")
	escapedURL := strings.ReplaceAll(url, ",", ";")
	status := "success"
	if !success {
		status = "failed"
	}
	escapedError := strings.ReplaceAll(errMsg, ",", ";")
	startStr := startTime.Format("2006-01-02 15:04:05")
	endStr := endTime.Format("2006-01-02 15:04:05")

	// Find and update the line with this URL
	for i, line := range lines {
		if strings.HasPrefix(line, escapedURL+",pending") {
			lines[i] = fmt.Sprintf("%s,%s,%s,%s,%s", escapedURL, status, escapedError, startStr, endStr)
			break
		}
	}

	// Write back
	content := strings.Join(lines, "\n")
	return os.WriteFile(csvPath, []byte(content), 0644)
}

// parseDownloadCSV reads a CSV file and returns pending/failed URLs for retry
func parseDownloadCSV(csvPath string) ([]string, error) {
	data, err := os.ReadFile(csvPath)
	if err != nil {
		return nil, err
	}

	reader := csv.NewReader(strings.NewReader(string(data)))
	records, err := reader.ReadAll()
	if err != nil {
		return nil, err
	}

	var pendingURLs []string
	for i, record := range records {
		if i == 0 { // Skip header
			continue
		}
		if len(record) < 2 {
			continue
		}
		url := record[0]
		status := record[1]
		// Get URLs that are pending or failed (can be retried)
		if url != "" && (status == "pending" || status == "failed") {
			pendingURLs = append(pendingURLs, url)
		}
	}
	return pendingURLs, nil
}

// CreateChannelFolder creates a folder for a channel inside outputDir and returns the path.
// Folder name format: username_platform
func (a *App) CreateChannelFolder(channelURL string, outputDir string) string {
	username := extractUsername(channelURL)
	platform := getPlatformName(channelURL)
	folderName := fmt.Sprintf("%s_%s", username, platform)
	channelFolder := filepath.Join(outputDir, folderName)

	if err := os.MkdirAll(channelFolder, 0755); err != nil {
		fmt.Printf("[WARN] Could not create channel folder: %v\n", err)
		return ""
	}
	fmt.Printf("[DEBUG] Created channel folder: %s\n", channelFolder)
	return channelFolder
}

// CreateChannelProgressCsv creates a CSV file for channel videos (called after scanning)
// CSV format: video_number,url,status,error_message
func (a *App) CreateChannelProgressCsv(channelURL string, outputDir string, urls []string) string {
	if len(urls) == 0 {
		return ""
	}

	// Write CSV directly to outputDir (no subfolder creation)
	if err := os.MkdirAll(outputDir, 0755); err != nil {
		fmt.Printf("[WARN] Could not create channel folder: %v\n", err)
		return ""
	}

	csvPath := filepath.Join(outputDir, "progress.csv")

	// Create CSV content
	var content strings.Builder
	content.WriteString("video_number,url,status,error_message\n")

	for i, url := range urls {
		// Escape quotes in URL for CSV format
		escapedUrl := strings.ReplaceAll(url, "\"", "\"\"")
		content.WriteString(fmt.Sprintf("%d,\"%s\",pending,\n", i+1, escapedUrl))
	}

	if err := os.WriteFile(csvPath, []byte(content.String()), 0644); err != nil {
		fmt.Printf("[WARN] Could not create progress CSV file: %v\n", err)
		return ""
	}

	// CRITICAL: Set global progress file so download can update it
	currentProgressFile = csvPath
	fmt.Printf("[DEBUG] Created and set progress CSV file: %s\n", csvPath)
	return csvPath
}

// UpdateProgressCSV updates the status of a URL in the CSV progress file
// CSV format: video_number,url,status,error_message
func UpdateProgressCSV(csvPath string, url string, status string, errMsg string) error {
	if csvPath == "" {
		return nil
	}

	if _, err := os.Stat(csvPath); os.IsNotExist(err) {
		fmt.Printf("[WARN] Progress CSV file does not exist: %s\n", csvPath)
		return err
	}

	data, err := os.ReadFile(csvPath)
	if err != nil {
		return err
	}

	lines := strings.Split(string(data), "\n")
	var newLines []string
	updated := false

	for i, line := range lines {
		// Skip header line
		if i == 0 && strings.HasPrefix(line, "video_number") {
			newLines = append(newLines, line)
			continue
		}

		if strings.TrimSpace(line) == "" {
			continue
		}

		// Parse CSV line (handle quoted fields)
		fields := parseCSVLine(line)
		if len(fields) < 3 {
			newLines = append(newLines, line)
			continue
		}

		// Check if this line contains the URL we're looking for
		lineURL := fields[1]
		if strings.TrimSpace(lineURL) == strings.TrimSpace(url) {
			// Update status and error message
			fields[2] = status
			if len(fields) >= 4 {
				// Escape quotes in error message
				escapedErr := strings.ReplaceAll(errMsg, "\"", "\"\"")
				fields[3] = escapedErr
			}
			newLines = append(newLines, strings.Join(fields, ","))
			updated = true
		} else {
			newLines = append(newLines, line)
		}
	}

	if !updated {
		fmt.Printf("[WARN] URL not found in CSV: %s\n", url)
		return nil
	}

	// Write updated content back to file
	newContent := strings.Join(newLines, "\n")
	if err := os.WriteFile(csvPath, []byte(newContent), 0644); err != nil {
		return err
	}

	fmt.Printf("[DEBUG] Updated CSV progress: %s -> %s\n", url, status)
	return nil
}

// parseCSVLine parses a CSV line handling quoted fields
func parseCSVLine(line string) []string {
	var fields []string
	var current strings.Builder
	inQuotes := false

	for i := 0; i < len(line); i++ {
		c := line[i]

		if c == '"' {
			if inQuotes {
				// Check if next char is also a quote (escaped quote)
				if i+1 < len(line) && line[i+1] == '"' {
					current.WriteByte('"')
					i++
				} else {
					inQuotes = false
				}
			} else {
				inQuotes = true
			}
		} else if c == ',' && !inQuotes {
			fields = append(fields, current.String())
			current.Reset()
		} else {
			current.WriteByte(c)
		}
	}

	fields = append(fields, current.String())
	return fields
}

// UpdateProgressTxt updates status of a URL in the progress file
func UpdateProgressTxt(txtPath string, url string, success bool, errMsg string) error {
	if txtPath == "" {
		return nil
	}

	data, err := os.ReadFile(txtPath)
	if err != nil {
		return err
	}

	lines := strings.Split(string(data), "\n")
	status := "[SUCCESS ]"
	prefix := "[PENDING ]"
	if !success {
		status = "[FAILED  ]"
	}

	// Find and update the line with this URL
	for i, line := range lines {
		if strings.Contains(line, url) && strings.Contains(line, "[PENDING ]") {
			// Replace status prefix
			lines[i] = strings.Replace(lines[i], prefix, status, 1)
			break
		}
	}

	content := strings.Join(lines, "\n")
	return os.WriteFile(txtPath, []byte(content), 0644)
}

// RetryFailedFromTxt reads a progress file and returns pending/failed URLs for retry
func RetryFailedFromTxt(txtPath string) ([]string, error) {
	data, err := os.ReadFile(txtPath)
	if err != nil {
		return nil, err
	}

	var pendingURLs []string
	lines := strings.Split(string(data), "\n")

	for _, line := range lines {
		// Include: PENDING, FAILED, and STOPPED - exclude SUCCESS
		if strings.Contains(line, "[PENDING ]") ||
			strings.Contains(line, "[FAILED  ]") ||
			strings.Contains(line, "[STOPPED]") {
			// Extract URL from line
			url := extractURLFromLine(line)
			if url != "" {
				pendingURLs = append(pendingURLs, url)
			}
		}
	}
	return pendingURLs, nil
}

// ReadProgressFile reads a progress file and returns pending/failed URLs (no download)
func (a *App) ReadProgressFile(txtPath string) []map[string]interface{} {
	fmt.Printf("=== ReadProgressFile called ===\n")
	fmt.Printf("[DEBUG] Progress file: %s\n", txtPath)

	// CRITICAL: Set global progress file so StartBatchDownloadWithProgress can update it
	currentProgressFile = txtPath
	fmt.Printf("[DEBUG] Set currentProgressFile to: %s\n", currentProgressFile)

	var pendingURLs []string
	var err error

	// Auto-detect file type and call appropriate function
	if strings.HasSuffix(txtPath, ".csv") {
		pendingURLs, err = RetryFailedFromCsv(txtPath)
	} else {
		pendingURLs, err = RetryFailedFromTxt(txtPath)
	}

	if err != nil {
		fmt.Printf("[ERROR] Failed to read progress file: %v\n", err)
		return []map[string]interface{}{
			{"url": "", "success": false, "error": "Khong the doc file: " + err.Error()},
		}
	}

	fmt.Printf("[DEBUG] Found %d pending/failed URLs\n", len(pendingURLs))

	if len(pendingURLs) == 0 {
		fmt.Printf("[DEBUG] No pending or failed URLs in file\n")
		return []map[string]interface{}{
			{"url": "", "success": false, "error": "Khong co link nao pending hoac failed"},
		}
	}

	// Save progress file path for later update (CRITICAL)
	currentProgressFile = txtPath
	fmt.Printf("[DEBUG] Saved currentProgressFile: %s\n", currentProgressFile)

	// Return URLs without starting download
	result := make([]map[string]interface{}, len(pendingURLs))
	for i, url := range pendingURLs {
		result[i] = map[string]interface{}{
			"url":     url,
			"success": true,
			"action":  "added_to_list",
		}
	}

	fmt.Printf("[DEBUG] Added %d URLs to list\n", len(pendingURLs))
	return result
}

// UpdateProgressFileAfterDownload updates the CSV progress file
// CSV format: video_number,url,status,error_message
func UpdateProgressFileAfterDownload(progressFile string, results []map[string]interface{}) {
	fmt.Printf("[DEBUG] === UpdateProgressFileAfterDownload START (CSV) ===\n")
	fmt.Printf("[DEBUG] Progress file: %s\n", progressFile)
	fmt.Printf("[DEBUG] Results count: %d\n", len(results))

	if progressFile == "" {
		fmt.Printf("[DEBUG] No progress file to update\n")
		return
	}

	// Check file extension - only process CSV files
	if !strings.HasSuffix(progressFile, ".csv") {
		fmt.Printf("[DEBUG] Not a CSV file, skipping update\n")
		return
	}

	if _, err := os.Stat(progressFile); os.IsNotExist(err) {
		fmt.Printf("[WARN] Progress CSV file does not exist: %s\n", progressFile)
		return
	}

	data, err := os.ReadFile(progressFile)
	if err != nil {
		fmt.Printf("[WARN] Could not read progress file: %v\n", err)
		return
	}

	lines := strings.Split(string(data), "\n")
	fmt.Printf("[DEBUG] Total lines in file: %d\n", len(lines))

	successCount := 0
	failedCount := 0
	stoppedCount := 0

	// Create URL -> line index map
	urlMap := make(map[string]int)
	for i, line := range lines {
		if i == 0 && strings.HasPrefix(line, "video_number") {
			continue // Skip header
		}
		fields := parseCSVLine(line)
		if len(fields) >= 2 {
			urlMap[strings.TrimSpace(fields[1])] = i
		}
	}

	// Process each result
	for _, result := range results {
		url, ok := result["url"].(string)
		if !ok {
			continue
		}

		success, _ := result["success"].(bool)
		errorMsg, _ := result["error"].(string)

		// Check if stopped
		isStopped := errorMsg == "da dung" || errorMsg == "stopped" ||
			(strings.Contains(strings.ToLower(errorMsg), "stop"))

		// Find line index
		lineIdx := -1
		if idx, found := urlMap[strings.TrimSpace(url)]; found {
			lineIdx = idx
		}

		fmt.Printf("[DEBUG] Processing result: URL=%s, success=%v, isStopped=%v, lineIdx=%d\n",
			truncateURL(url), success, isStopped, lineIdx)

		if lineIdx < 0 || lineIdx >= len(lines) {
			fmt.Printf("[WARN] URL not found in CSV: %s\n", truncateURL(url))
			continue
		}

		// Parse and update the line
		fields := parseCSVLine(lines[lineIdx])
		if len(fields) < 4 {
			// Ensure we have enough fields
			for len(fields) < 4 {
				fields = append(fields, "")
			}
		}

		if success {
			fields[2] = "success"
			fields[3] = ""
			successCount++
		} else if isStopped {
			fields[2] = "stopped"
			fields[3] = errorMsg
			stoppedCount++
		} else {
			fields[2] = "failed"
			fields[3] = errorMsg
			failedCount++
		}

		// Rebuild CSV line
		var newLine strings.Builder
		for j, field := range fields {
			if j > 0 {
				newLine.WriteString(",")
			}
			// Quote fields that contain commas or quotes
			if strings.ContainsAny(field, ",\"\n") {
				escaped := strings.ReplaceAll(field, "\"", "\"\"")
				newLine.WriteString(fmt.Sprintf("\"%s\"", escaped))
			} else {
				newLine.WriteString(field)
			}
		}
		lines[lineIdx] = newLine.String()
	}

	// Write back to file
	newContent := strings.Join(lines, "\n")
	if err := os.WriteFile(progressFile, []byte(newContent), 0644); err != nil {
		fmt.Printf("[WARN] Could not update progress file: %v\n", err)
		return
	}

	fmt.Printf("[DEBUG] Updated CSV progress file: success=%d, failed=%d, stopped=%d\n",
		successCount, failedCount, stoppedCount)
}

// RetryFailedFromCsv reads a CSV progress file and returns URLs that are pending or failed
func RetryFailedFromCsv(csvPath string) ([]string, error) {
	if csvPath == "" {
		return nil, fmt.Errorf("CSV path is empty")
	}

	if _, err := os.Stat(csvPath); os.IsNotExist(err) {
		return nil, fmt.Errorf("CSV file does not exist: %s", csvPath)
	}

	data, err := os.ReadFile(csvPath)
	if err != nil {
		return nil, err
	}

	lines := strings.Split(string(data), "\n")
	pendingURLs := make([]string, 0)

	for i, line := range lines {
		// Skip header
		if i == 0 && strings.HasPrefix(line, "video_number") {
			continue
		}

		if strings.TrimSpace(line) == "" {
			continue
		}

		fields := parseCSVLine(line)
		if len(fields) < 3 {
			continue
		}

		url := strings.TrimSpace(fields[1])
		status := strings.TrimSpace(fields[2])

		// Get URLs that are pending or failed (can be retried)
		if url != "" && (status == "pending" || status == "failed") {
			pendingURLs = append(pendingURLs, url)
		}
	}
	return pendingURLs, nil
}

// normalizeURLForMatch normalizes URL for matching purposes
func normalizeURLForMatch(url string) string {
	url = strings.TrimSpace(url)
	url = strings.ToLower(url)

	// Remove trailing slashes
	url = strings.TrimSuffix(url, "/")

	// Remove common tracking parameters
	url = strings.Split(url, "?")[0]

	// Extract video ID patterns for better matching
	// YouTube
	if strings.Contains(url, "youtube.com/watch") {
		if strings.Contains(url, "v=") {
			parts := strings.Split(url, "v=")
			if len(parts) > 1 {
				id := parts[len(parts)-1]
				if idx := strings.IndexAny(id, "&"); idx > 0 {
					id = id[:idx]
				}
				return "youtube.com/watch?v=" + id
			}
		}
	} else if strings.Contains(url, "youtu.be/") {
		parts := strings.Split(url, "youtu.be/")
		if len(parts) > 1 {
			id := parts[len(parts)-1]
			if idx := strings.IndexAny(id, "?"); idx > 0 {
				id = id[:idx]
			}
			return "youtu.be/" + id
		}
	}

	return url
}

// extractURLFromLine extracts URL from a progress file line
// Format: "[STATUS] #NUM | URL" or "[STATUS] URL"
func extractURLFromLine(line string) string {
	line = strings.TrimSpace(line)

	// Skip header/comments
	if strings.HasPrefix(line, "=") || strings.HasPrefix(line, "#") ||
		strings.HasPrefix(line, "STATUS") || strings.HasPrefix(line, "Total") ||
		strings.HasPrefix(line, "CHANNEL") || strings.HasPrefix(line, "Platform") ||
		strings.HasPrefix(line, "Created") || strings.HasPrefix(line, "VIDEO") ||
		strings.HasPrefix(line, "END") || strings.HasPrefix(line, "LEGEND") ||
		strings.HasPrefix(line, "-------------------------------------------------") {
		return ""
	}

	// Extract URL after " | " separator
	if strings.Contains(line, "|") {
		parts := strings.SplitN(line, "|", 2)
		if len(parts) >= 2 {
			url := strings.TrimSpace(parts[1])
			// Check if it looks like a URL
			if strings.HasPrefix(url, "http://") || strings.HasPrefix(url, "https://") {
				return url
			}
		}
	}

	// Try to find URL directly in line
	// Remove status prefix first
	trimmed := strings.TrimPrefix(line, "[PENDING ]")
	trimmed = strings.TrimPrefix(trimmed, "[FAILED  ]")
	trimmed = strings.TrimPrefix(trimmed, "[STOPPED]")
	trimmed = strings.TrimPrefix(trimmed, "[SUCCESS ]")
	trimmed = strings.TrimPrefix(trimmed, "[DOWNLOAD]")
	trimmed = strings.TrimPrefix(trimmed, "[COMPLETE]")
	trimmed = strings.TrimSpace(trimmed)

	// Check if it starts with http
	if strings.HasPrefix(trimmed, "http://") || strings.HasPrefix(trimmed, "https://") {
		return trimmed
	}

	return ""
}

// truncateURL returns a shortened version of URL for logging
func truncateURL(url string) string {
	if len(url) > 50 {
		return url[:50] + "..."
	}
	return url
}

// truncateString returns a shortened version of string for logging
func truncateString(s string, maxLen int) string {
	if len(s) > maxLen {
		return s[:maxLen] + "..."
	}
	return s
}

// updateStatusInLine updates the status prefix in a line
func updateStatusInLine(line string, newStatus string) string {
	// Replace any existing status
	for _, oldStatus := range []string{"[PENDING ]", "[SUCCESS ]", "[FAILED  ]"} {
		if strings.Contains(line, oldStatus) {
			return strings.Replace(line, oldStatus, newStatus, 1)
		}
	}
	// If no status found, prepend
	return newStatus + " " + line
}

// ResetProgressFile resets the current progress file path
func ResetProgressFile() {
	currentProgressFile = ""
}

// RetryFromProgressFile imports a progress file and starts downloading (saves to outputDir directly)
func (a *App) RetryFromProgressFile(txtPath string, outputDir string, quality string) []map[string]interface{} {
	fmt.Printf("=== RetryFromProgressFile called ===\n")
	fmt.Printf("[DEBUG] Progress file: %s\n", txtPath)

	pendingURLs, err := RetryFailedFromTxt(txtPath)
	if err != nil {
		return []map[string]interface{}{
			{"url": "", "success": false, "error": "Khong the doc file: " + err.Error()},
		}
	}

	if len(pendingURLs) == 0 {
		return []map[string]interface{}{
			{"url": "", "success": false, "error": "Khong co link nao pending hoac failed"},
		}
	}

	fmt.Printf("[DEBUG] Found %d pending/failed URLs to retry\n", len(pendingURLs))
	// Use direct download (no subfolder creation)
	return a.StartBatchDownloadDirect(pendingURLs, outputDir, quality, 3)
}

// WriteChannelLog creates a log file for a channel with success/failed status
func WriteChannelLog(channelURL string, outputDir string, results []map[string]interface{}) (string, error) {
	// Write log directly to outputDir (no subfolder)
	if err := os.MkdirAll(outputDir, 0755); err != nil {
		return "", err
	}

	logPath := filepath.Join(outputDir, "channel_log.txt")

	var content strings.Builder
	content.WriteString("# Channel Download Log\n")
	content.WriteString(fmt.Sprintf("# Channel: %s\n", channelURL))
	content.WriteString(fmt.Sprintf("# Last Updated: %s\n", time.Now().Format("2006-01-02 15:04:05")))
	content.WriteString("#\n")

	// Write successful downloads
	content.WriteString("# SUCCESS\n")
	successCount := 0
	for _, r := range results {
		if r["success"] == true {
			content.WriteString(r["url"].(string) + "\n")
			successCount++
		}
	}

	// Write failed downloads
	content.WriteString("\n# FAILED\n")
	failedCount := 0
	for _, r := range results {
		if r["success"] == false {
			errMsg := ""
			if err, ok := r["error"].(string); ok {
				errMsg = err
			}
			content.WriteString(fmt.Sprintf("%s | %s\n", r["url"].(string), errMsg))
			failedCount++
		}
	}

	content.WriteString(fmt.Sprintf("\n# Summary: %d success, %d failed\n", successCount, failedCount))

	if err := os.WriteFile(logPath, []byte(content.String()), 0644); err != nil {
		return "", err
	}

	return logPath, nil
}

// ReadChannelLog reads a channel log file and returns failed URLs for retry
func ReadChannelLog(logPath string) ([]string, error) {
	data, err := os.ReadFile(logPath)
	if err != nil {
		return nil, err
	}

	var failedURLs []string
	inFailedSection := false

	lines := strings.Split(string(data), "\n")
	for _, line := range lines {
		line = strings.TrimSpace(line)

		// Check for section headers
		if strings.HasPrefix(line, "#") {
			if strings.HasPrefix(line, "# FAILED") {
				inFailedSection = true
			} else {
				inFailedSection = false
			}
			continue
		}

		// Skip empty lines and metadata lines
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}

		// If in failed section, extract URL (before the | separator)
		if inFailedSection {
			url := line
			if idx := strings.Index(line, " | "); idx > 0 {
				url = strings.TrimSpace(line[:idx])
			}
			if url != "" {
				failedURLs = append(failedURLs, url)
			}
		}
	}

	return failedURLs, nil
}

// GetChannelLogFiles returns all channel log files in a directory
func GetChannelLogFiles(dir string) ([]string, error) {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return nil, err
	}

	var logFiles []string
	for _, entry := range entries {
		if entry.IsDir() {
			// Search in subfolders
			subDir := filepath.Join(dir, entry.Name())
			subLogs, _ := GetChannelLogFiles(subDir)
			logFiles = append(logFiles, subLogs...)
		} else if strings.HasPrefix(entry.Name(), "channel_log_") && strings.HasSuffix(entry.Name(), ".txt") {
			logFiles = append(logFiles, filepath.Join(dir, entry.Name()))
		}
	}

	return logFiles, nil
}

// ============ VIDEO METADATA (View Count) ============

type VideoMetadata struct {
	URL      string `json:"url"`
	Title    string `json:"title"`
	ViewCount int64  `json:"viewCount"`
	Duration  int64  `json:"duration"`
}

// GetChannelVideosWithDetails fetches video URLs and metadata including view count.
// Uses a two-step approach: first get video IDs quickly, then fetch full metadata in parallel.
func (a *App) GetChannelVideosWithDetails(channelURL string) ([]VideoMetadata, error) {
	channelURL = strings.TrimSpace(channelURL)
	if channelURL == "" {
		return []VideoMetadata{}, nil
	}

	if err := ensureYTDL(); err != nil {
		fmt.Printf("GetChannelVideosWithDetails: ensureYTDL error: %v\n", err)
		return []VideoMetadata{}, err
	}

	ytDlpPath, err := getYTDLPath()
	if err != nil {
		return []VideoMetadata{}, err
	}

	platform := getPlatformName(channelURL)

	// Single fast flat-playlist JSON request: fetches URL, Title, ViewCount, Duration in ~2-3s
	// without firing hundreds of per-video requests that trigger YouTube's anti-bot IP block.
	fmt.Printf("[GetChannelVideosWithDetails] Fast flat-playlist scan: %s\n", channelURL)
	args := []string{
		"--flat-playlist",
		"--dump-json",
		"--ignore-errors",
		"--no-warnings",
		"--no-check-certificate",
		"--playlist-end", "5000",
	}
	if cookiesFile := getActiveCookiesFile(); cookiesFile != "" {
		args = append(args, "--cookies", cookiesFile)
	}
	if platform == "TikTok" {
		args = append(args, "--geo-bypass", "--geo-bypass-country", "US")
	}
	args = append(args, channelURL)

	cmd := runYTDL(ytDlpPath, args...)
	var stdout bytes.Buffer
	var stderr bytes.Buffer
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr

	runErr := cmd.Run()
	rawOut := stdout.Bytes()

	// Parse whatever JSON lines succeeded even if yt-dlp returned a partial exit error
	if len(bytes.TrimSpace(rawOut)) > 0 {
		metas, parseErr := parseVideoMetadata(rawOut, platform)
		if parseErr == nil && len(metas) > 0 {
			// Normalize URLs & deduplicate
			results := make([]VideoMetadata, 0, len(metas))
			seenURL := make(map[string]bool, len(metas))
			for _, m := range metas {
				u := strings.TrimSpace(m.URL)
				if u == "" {
					continue
				}
				if !strings.HasPrefix(u, "http://") && !strings.HasPrefix(u, "https://") {
					if platform == "YouTube" {
						u = "https://www.youtube.com/watch?v=" + u
					} else if platform == "TikTok" {
						u = "https://www.tiktok.com/@/video/" + u
					}
				}
				m.URL = u
				if !seenURL[u] {
					seenURL[u] = true
					results = append(results, m)
				}
			}
			if len(results) > 0 {
				fmt.Printf("[GetChannelVideosWithDetails] Fast scan got %d videos\n", len(results))
				return results, nil
			}
		}
	}

	// Fallback: --flat-playlist --print %(id)s (never discard found IDs!)
	fmt.Printf("[GetChannelVideosWithDetails] Fallback ID scan (prev err=%v, stderr=%s)\n", runErr, truncateString(strings.TrimSpace(stderr.String()), 200))
	idArgs := []string{
		"--flat-playlist",
		"--print", "%(id)s",
		"--ignore-errors",
		"--no-warnings",
		"--no-check-certificate",
		"--playlist-end", "5000",
	}
	if cookiesFile := getActiveCookiesFile(); cookiesFile != "" {
		idArgs = append(idArgs, "--cookies", cookiesFile)
	}
	idArgs = append(idArgs, channelURL)

	idCmd := runYTDL(ytDlpPath, idArgs...)
	var idStdout bytes.Buffer
	var idStderr bytes.Buffer
	idCmd.Stdout = &idStdout
	idCmd.Stderr = &idStderr
	idErr := idCmd.Run()

	rawIDs := strings.Split(strings.TrimSpace(idStdout.String()), "\n")
	results := make([]VideoMetadata, 0, len(rawIDs))
	seen := make(map[string]bool)
	for _, line := range rawIDs {
		id := strings.TrimSpace(line)
		if id == "" || seen[id] || strings.Contains(id, " ") {
			continue
		}
		seen[id] = true
		var u string
		if platform == "TikTok" {
			u = "https://www.tiktok.com/@/video/" + id
		} else {
			u = "https://www.youtube.com/watch?v=" + id
		}
		results = append(results, VideoMetadata{URL: u})
	}

	if len(results) > 0 {
		fmt.Printf("[GetChannelVideosWithDetails] Fallback ID scan got %d videos\n", len(results))
		return results, nil
	}

	if idErr != nil {
		errMsg := extractYTDLPErrorMessage(idStderr.String())
		return []VideoMetadata{}, fmt.Errorf("%s", errMsg)
	}
	return []VideoMetadata{}, nil
}

// fetchVideoMetadata fetches full metadata for a single video URL using yt-dlp --no-playlist
func (a *App) fetchVideoMetadata(ytDlpPath, videoURL, platform string) VideoMetadata {
	args := []string{
		"--dump-json",
		"--no-warnings",
		"--no-check-certificate",
		"--no-playlist",
	}
	if cookiesFile := getActiveCookiesFile(); cookiesFile != "" {
		args = append(args, "--cookies", cookiesFile)
	}
	if platform == "TikTok" {
		args = append(args, "--geo-bypass", "--geo-bypass-country", "US")
	}
	args = append(args, videoURL)

	cmd := runYTDL(ytDlpPath, args...)
	cmd.SysProcAttr = &syscall.SysProcAttr{HideWindow: true}
	output, err := cmd.CombinedOutput()
	if err != nil {
		// Silently skip failed fetches
		return VideoMetadata{}
	}

	metas, parseErr := parseVideoMetadata(output, platform)
	if parseErr != nil || len(metas) == 0 {
		return VideoMetadata{}
	}
	return metas[0]
}

// FetchVideoMetadata - Wails-exposed function to fetch metadata for a single video URL.
// Used by the Quick Add feature to get video titles.
func (a *App) FetchVideoMetadata(url string) map[string]interface{} {
	if err := ensureYTDL(); err != nil {
		return map[string]interface{}{
			"success": false,
			"error":   err.Error(),
		}
	}

	ytDlpPath, err := getYTDLPath()
	if err != nil {
		return map[string]interface{}{
			"success": false,
			"error":   "yt-dlp not found",
		}
	}

	platform := getPlatformName(url)
	meta := a.fetchVideoMetadata(ytDlpPath, url, platform)

	if meta.URL == "" {
		return map[string]interface{}{
			"success":    false,
			"error":       "Could not fetch video metadata",
			"url":         url,
			"platform":    platform,
			"title":       "",
			"viewCount":   0,
			"duration":    0,
		}
	}

	return map[string]interface{}{
		"success":   true,
		"url":       meta.URL,
		"platform":  platform,
		"title":     meta.Title,
		"viewCount": meta.ViewCount,
		"duration":  meta.Duration,
	}
}

// extractViewCount extracts view count from a yt-dlp JSON entry, trying multiple field names per platform.
// yt-dlp uses "view_count" for YouTube/Facebook, but may use different keys for TikTok/Instagram.
func extractViewCount(entry map[string]interface{}, platform string) int64 {
	// Define platform-specific field name priority lists
	var fieldNames []string
	switch platform {
	case "TikTok":
		// TikTok: yt-dlp may use play_count, view_count, or viewer_count
		fieldNames = []string{"play_count", "view_count", "viewer_count"}
	case "Instagram":
		// Instagram: yt-dlp typically uses view_count or play_count
		fieldNames = []string{"view_count", "play_count", "viewer_count"}
	case "Facebook":
		// Facebook: yt-dlp uses view_count or total_views
		fieldNames = []string{"view_count", "total_views", "views", "view"}
	default: // YouTube and others
		fieldNames = []string{"view_count", "view"}
	}

	// Try each field in order
	for _, field := range fieldNames {
		if val, ok := entry[field]; ok {
			switch v := val.(type) {
			case float64:
				return int64(v)
			case int64:
				return v
			case int:
				return int64(v)
			case string:
				if v == "" {
					continue
				}
				if n, err := strconv.ParseInt(v, 10, 64); err == nil {
					return n
				}
			}
		}
	}

	// Try common fallback: "stats" nested object (some platforms)
	if stats, ok := entry["stats"].(map[string]interface{}); ok {
		for _, field := range []string{"view_count", "views", "play_count"} {
			if val, ok := stats[field]; ok {
				if v, ok := val.(float64); ok {
					return int64(v)
				}
				if v, ok := val.(int64); ok {
					return v
				}
			}
		}
	}

	// Last fallback: iterate over all keys looking for anything with "view" in the name
	for key, val := range entry {
		if strings.Contains(strings.ToLower(key), "view") || strings.Contains(strings.ToLower(key), "play") {
			switch v := val.(type) {
			case float64:
				return int64(v)
			case int64:
				return v
			case int:
				return int64(v)
			}
		}
	}

	return 0
}

func parseVideoMetadata(output []byte, platform string) ([]VideoMetadata, error) {
	// Try parsing as array of video objects
	var entries []map[string]interface{}
	if err := json.Unmarshal(output, &entries); err != nil {
		// Try parsing as single object or newline-separated JSON
		lines := strings.Split(strings.TrimSpace(string(output)), "\n")
		entries = make([]map[string]interface{}, 0, len(lines))
		for _, line := range lines {
			line = strings.TrimSpace(line)
			if line == "" {
				continue
			}
			var obj map[string]interface{}
			if err2 := json.Unmarshal([]byte(line), &obj); err2 == nil {
				entries = append(entries, obj)
			}
		}
	}

	result := make([]VideoMetadata, 0, len(entries))
	seenID := make(map[string]bool)

	for _, entry := range entries {
		id, _ := entry["id"].(string)
		if id == "" || seenID[id] {
			continue
		}
		seenID[id] = true

		var url string
		if wu, ok := entry["webpage_url"].(string); ok && wu != "" {
			url = wu
		} else if u, ok := entry["url"].(string); ok && u != "" {
			url = u
		} else if id != "" {
			switch platform {
			case "YouTube":
				url = "https://www.youtube.com/watch?v=" + id
			case "TikTok":
				url = "https://www.tiktok.com/@/video/" + id
			}
		}

		title, _ := entry["title"].(string)

		viewCount := extractViewCount(entry, platform)

		var duration int64
		if dur, ok := entry["duration"].(float64); ok {
			duration = int64(dur)
		}

		if url != "" {
			result = append(result, VideoMetadata{
				URL:       url,
				Title:     title,
				ViewCount: viewCount,
				Duration:  duration,
			})
		}
	}

	return result, nil
}

// ============ UPDATE SYSTEM ============

const (
	updateOwner       = "Bach1711"
	updateRepo        = "New-batch-downloader"
	updateAPIBase     = "https://api.github.com/repos/" + updateOwner + "/" + updateRepo + "/releases/latest"
	updateDownloadURL = "https://github.com/" + updateOwner + "/" + updateRepo + "/releases/download"
	updateExeName     = "MASYS.video.downloader.exe"
)

// appVersion is embedded directly into the binary at build time.
// Update this value for each release, and keep wails.json in sync.
const appVersion = "1.3.2"

type UpdateInfo struct {
	HasUpdate  bool   `json:"hasUpdate"`
	Current    string `json:"current"`
	Latest     string `json:"latest"`
	DownloadURL string `json:"downloadURL"`
	ChecksumURL string `json:"checksumURL"`
	Body       string `json:"body"`
}

type downloadProgress struct {
	Percent int
	Status  string
}

// GetCurrentVersion returns the app version embedded in the binary
func (a *App) GetCurrentVersion() string {
	return appVersion
}

// CheckForUpdate queries GitHub API for the latest release and returns update info
func (a *App) CheckForUpdate() (UpdateInfo, error) {
	currentVer := a.GetCurrentVersion()
	info := UpdateInfo{Current: currentVer, HasUpdate: false}

	client := &http.Client{Timeout: 15 * time.Second}
	req, err := http.NewRequest("GET", updateAPIBase, nil)
	if err != nil {
		return info, err
	}
	req.Header.Set("User-Agent", "MASYS-Updater/1.0")
	resp, err := client.Do(req)
	if err != nil {
		return info, fmt.Errorf("khong the ket noi GitHub: %v", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != 200 {
		return info, fmt.Errorf("GitHub API tra loi: %s", resp.Status)
	}

	var release map[string]interface{}
	if err := json.NewDecoder(resp.Body).Decode(&release); err != nil {
		return info, err
	}

	tag, _ := release["tag_name"].(string)
	latestVer := strings.TrimPrefix(tag, "v")
	info.Latest = latestVer
	info.Body, _ = release["body"].(string)

	if latestVer == "" || latestVer == currentVer {
		return info, nil
	}

	// Simple version comparison
	cParts := strings.Split(currentVer, ".")
	lParts := strings.Split(latestVer, ".")
	for i := 0; i < max(len(cParts), len(lParts)); i++ {
		c := 0
		l := 0
		if i < len(cParts) {
			if v, err := strconv.Atoi(cParts[i]); err == nil {
				c = v
			}
		}
		if i < len(lParts) {
			if v, err := strconv.Atoi(lParts[i]); err == nil {
				l = v
			}
		}
		if l > c {
			info.HasUpdate = true
			break
		}
		if c > l {
			break
		}
	}

	if info.HasUpdate {
		info.DownloadURL = updateDownloadURL + "/" + tag + "/" + updateExeName
		info.ChecksumURL = updateDownloadURL + "/" + tag + "/SHA256SUMS.txt"
	}

	return info, nil
}

// DownloadUpdate downloads the new exe, verifies checksum, and triggers installation
func (a *App) DownloadUpdate(progressCallback string) error {
	wailsruntime.EventsEmit(a.ctx, "update-progress", downloadProgress{Percent: 0, Status: "Dang kiem tra cap nhat..."})

	updateInfo, err := a.CheckForUpdate()
	if err != nil {
		return err
	}
	if !updateInfo.HasUpdate {
		return fmt.Errorf("khong co cap nhat moi")
	}

	// 1. Download checksum file
	checksumData, err := a.downloadFile(updateInfo.ChecksumURL, "SHA256SUMS.txt", 10)
	if err != nil {
		return fmt.Errorf("khong the tai checksum: %v", err)
	}

	// 2. Download new exe
	wailsruntime.EventsEmit(a.ctx, "update-progress", downloadProgress{Percent: 0, Status: "Dang tai xuong phien ban moi..."})
	newExeData, err := a.downloadFileWithProgress(updateInfo.DownloadURL, updateExeName, func(p int) {
		wailsruntime.EventsEmit(a.ctx, "update-progress", downloadProgress{Percent: p, Status: fmt.Sprintf("Dang tai xuong: %d%%", p)})
	})
	if err != nil {
		return fmt.Errorf("khong the tai file cap nhat: %v", err)
	}

	// 3. Verify checksum
	if err := a.verifyChecksum(newExeData, checksumData, updateExeName); err != nil {
		return err
	}

	// 4. Stage the update
	wailsruntime.EventsEmit(a.ctx, "update-progress", downloadProgress{Percent: 100, Status: "Dang cai dat..."})
	if err := a.stageUpdate(newExeData, updateExeName, updateInfo.Latest); err != nil {
		return err
	}

	wailsruntime.EventsEmit(a.ctx, "update-progress", downloadProgress{Percent: 100, Status: "Hoan tat! App se khoi dong lai."})
	return nil
}

func (a *App) downloadFile(url string, filename string, maxRetries int) ([]byte, error) {
	var lastErr error
	for i := 0; i < maxRetries; i++ {
		client := &http.Client{Timeout: 30 * time.Second}
		req, _ := http.NewRequest("GET", url, nil)
		req.Header.Set("User-Agent", "MASYS-Updater/1.0")
		resp, err := client.Do(req)
		if err != nil {
			lastErr = err
			time.Sleep(2 * time.Second)
			continue
		}
		defer resp.Body.Close()
		if resp.StatusCode != 200 {
			lastErr = fmt.Errorf("HTTP %d", resp.StatusCode)
			time.Sleep(2 * time.Second)
			continue
		}
		data, err := io.ReadAll(resp.Body)
		if err != nil {
			lastErr = err
			time.Sleep(2 * time.Second)
			continue
		}
		return data, nil
	}
	return nil, lastErr
}

func (a *App) downloadFileWithProgress(url string, filename string, onProgress func(int)) ([]byte, error) {
	client := &http.Client{Timeout: 300 * time.Second}
	req, _ := http.NewRequest("GET", url, nil)
	req.Header.Set("User-Agent", "MASYS-Updater/1.0")
	resp, err := client.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != 200 {
		return nil, fmt.Errorf("HTTP %d", resp.StatusCode)
	}

	totalSize, _ := strconv.ParseInt(resp.Header.Get("Content-Length"), 10, 64)
	var downloaded int64
	buf := make([]byte, 32*1024)
	var data []byte

	for {
		n, err := resp.Body.Read(buf)
		if n > 0 {
			data = append(data, buf[:n]...)
			downloaded += int64(n)
			if totalSize > 0 {
				p := int(float64(downloaded) / float64(totalSize) * 100)
				onProgress(p)
			}
		}
		if err == io.EOF {
			break
		}
		if err != nil {
			return nil, err
		}
	}
	return data, nil
}

func (a *App) verifyChecksum(fileData []byte, checksumData []byte, filename string) error {
	hash := sha256.Sum256(fileData)
	actualHash := strings.ToLower(hex.EncodeToString(hash[:]))

	scanner := bufio.NewReader(strings.NewReader(string(checksumData)))
	for {
		line, err := scanner.ReadString('\n')
		if err != nil && err != io.EOF {
			break
		}
		line = strings.TrimSpace(line)
		if line == "" || strings.HasPrefix(line, "#") {
			if err == io.EOF {
				break
			}
			continue
		}
		parts := strings.SplitN(line, " ", 2)
		if len(parts) < 2 {
			continue
		}
		expectedHash := strings.ToLower(strings.TrimSpace(parts[0]))
		fname := strings.TrimSpace(parts[1])
		if strings.HasPrefix(fname, "*") {
			fname = strings.TrimPrefix(fname, "*")
		}
		if fname == filename || fname == `"`+filename+`"` {
			if actualHash != expectedHash {
				return fmt.Errorf("checksum khong khop: cho nay=%s, mong muon=%s", actualHash, expectedHash)
			}
			return nil
		}
		if err == io.EOF {
			break
		}
	}
	return fmt.Errorf("khong tim thay checksum cho %s", filename)
}

func (a *App) stageUpdate(newExeData []byte, filename string, newVersion string) error {
	exePath, err := os.Executable()
	if err != nil {
		return fmt.Errorf("khong the xac dinh duong dan exe: %v", err)
	}
	updateDir := filepath.Join(os.TempDir(), "MASYS-Updater")
	if err := os.MkdirAll(updateDir, 0755); err != nil {
		return fmt.Errorf("khong the tao thu muc tam: %v", err)
	}

	newExePath := filepath.Join(updateDir, filename)
	if err := os.WriteFile(newExePath, newExeData, 0755); err != nil {
		return fmt.Errorf("khong the ghi file tam: %v", err)
	}

	script := fmt.Sprintf(`$ErrorActionPreference = 'Continue'
$exePath = '%s'
$newExe = '%s'
$newVersion = '%s'
$errorLog = Join-Path $env:TEMP "MASYS-Updater\update-error.log"

# Wait for the old app to fully exit
Start-Sleep -Seconds 3

# Try to copy with retries
$copySuccess = $false
$retry = 0
while ($retry -lt 10) {
    try {
        Copy-Item -Path $newExe -Destination $exePath -Force -ErrorAction Stop
        $copySuccess = $true
        break
    } catch {
        Start-Sleep -Seconds 2
        $retry++
    }
}

if ($copySuccess) {
    # Verify the copy by comparing file hash
    try {
        $oldHash = (Get-FileHash $exePath -Algorithm SHA256 -ErrorAction Stop).Hash
        $newHash = (Get-FileHash $newExe -Algorithm SHA256 -ErrorAction Stop).Hash
        if ($oldHash -eq $newHash) {
            # Clean up temp dir and launch
            Remove-Item -Path (Split-Path $newExe -Parent) -Recurse -Force -ErrorAction SilentlyContinue
            Start-Process $exePath
            exit 0
        }
    } catch {}

    # Hash mismatch or error - log and fall through to error dialog
    "$([datetime]::Now) Copy verification failed (hash mismatch or error): $_" | Out-File -FilePath $errorLog -Append
}

# Copy failed or hash mismatch — show error dialog, DO NOT restart old app
$msg = "Khong the cap nhat app len $newVersion." + [char]10 + [char]10 + "Nguyen nhan: khong the ghi de file dang chay (thuong la do quyen ghi vao Program Files)." + [char]10 + [char]10 + "Vui long tai file moi tu:" + [char]10 + "github.com/Bach1711/New-batch-downloader/releases" + [char]10 + "va thay the thu cong."
Add-Type -AssemblyName System.Windows.Forms
[System.Windows.Forms.MessageBox]::Show($msg, "Loi cap nhat - $newVersion", [System.Windows.Forms.MessageBoxButtons]::OK, [System.Windows.Forms.MessageBoxIcon]::Error)

# Clean up temp
Remove-Item -Path (Split-Path $newExe -Parent) -Recurse -Force -ErrorAction SilentlyContinue
exit 1
`, strings.ReplaceAll(exePath, "'", "''"), strings.ReplaceAll(newExePath, "'", "''"), newVersion)

	scriptPath := filepath.Join(updateDir, "update.ps1")
	if err := os.WriteFile(scriptPath, []byte(script), 0644); err != nil {
		return fmt.Errorf("khong the tao script cai dat: %v", err)
	}

	wailsruntime.EventsEmit(a.ctx, "update-progress", downloadProgress{Percent: 100, Status: "Hoan tat! App se khoi dong lai."})

	cmd := exec.Command("powershell", "-ExecutionPolicy", "Bypass", "-File", scriptPath)
	cmd.SysProcAttr = &syscall.SysProcAttr{HideWindow: true}
	if err := cmd.Start(); err != nil {
		return fmt.Errorf("khong the khoi dong script cai dat: %v", err)
	}

	time.Sleep(500 * time.Millisecond)
	os.Exit(0)
	return nil
}
