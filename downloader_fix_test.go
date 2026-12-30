package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestDownloadVideoDirectHelpersAndCookies(t *testing.T) {
	// 1. Verify quality sort rules (res = min(width,height), works for both 16:9 and 9:16 Shorts)
	if got := youtubeSortForQuality("1080p"); got != "res:1080,ext:mp4:m4a" {
		t.Fatalf("unexpected 1080p sort: %s", got)
	}
	if got := youtubeSortForQuality("720p"); got != "res:720,ext:mp4:m4a" {
		t.Fatalf("unexpected 720p sort: %s", got)
	}
	if got := youtubeSortForQuality("480p"); got != "res:480,ext:mp4:m4a" {
		t.Fatalf("unexpected 480p sort: %s", got)
	}
	if got := youtubeSortForQuality("best"); got != "ext:mp4:m4a" {
		t.Fatalf("unexpected best sort: %s", got)
	}

	// 2. Verify JS runtime detection (node is installed on dev machine)
	jsArgs := detectYTDLPJSRuntimeArgs()
	t.Logf("Detected JS runtime args: %v", jsArgs)
	if len(jsArgs) != 2 || jsArgs[0] != "--js-runtimes" {
		t.Errorf("expected --js-runtimes detection, got %v", jsArgs)
	}

	// 3. Verify error parsing & permanent error classification
	if !isPermanentYTDLPError("ERROR: [youtube] abc: Private video") {
		t.Errorf("expected Private video to be permanent")
	}
	if !isPermanentYTDLPError("ERROR: [youtube] abc: Sign in to confirm you\uFFFDre not a bot.") {
		t.Errorf("expected bot-check error to be classified as permanent (no pointless retry loop)")
	}
	if isPermanentYTDLPError("ERROR: unable to download video data: HTTP Error 403: Forbidden") {
		t.Errorf("expected HTTP 403 to be retryable (non-permanent)")
	}
	if msg := extractYTDLPErrorMessage("ERROR: HTTP Error 429: Too Many Requests"); !strings.Contains(msg, "429") {
		t.Errorf("expected 429 in extracted error, got %q", msg)
	}
	if msg := extractYTDLPErrorMessage("ERROR: [youtube] abc: Sign in to confirm you\uFFFDre not a bot."); !strings.Contains(msg, "cookies.txt") {
		t.Errorf("expected cookies.txt guidance in bot error message, got %q", msg)
	}

	// 4. Verify YouTube ID extraction & duplicate file check
	if id := extractYouTubeIDFromURL("https://www.youtube.com/watch?v=XPcN99f9r8w"); id != "XPcN99f9r8w" {
		t.Errorf("expected XPcN99f9r8w, got %q", id)
	}
	if id := extractYouTubeIDFromURL("https://www.youtube.com/shorts/9AdE0wojw7Q"); id != "9AdE0wojw7Q" {
		t.Errorf("expected 9AdE0wojw7Q, got %q", id)
	}
	tmpDir := t.TempDir()
	dummyMp4 := filepath.Join(tmpDir, "Sample Title [XPcN99f9r8w].mp4")
	if err := os.WriteFile(dummyMp4, make([]byte, 2048), 0644); err != nil {
		t.Fatal(err)
	}
	if !hasFileWithVideoID(tmpDir, "XPcN99f9r8w") {
		t.Errorf("expected hasFileWithVideoID to detect existing file with [XPcN99f9r8w]")
	}

	// 5. Verify cookies file state helper
	cookiePath := filepath.Join(tmpDir, "cookies.txt")
	if err := os.WriteFile(cookiePath, []byte("# Netscape HTTP Cookie File\n"), 0644); err != nil {
		t.Fatal(err)
	}
	cookiesFileMu.Lock()
	userCookiesFile = cookiePath
	cookiesFileMu.Unlock()
	if got := getActiveCookiesFile(); got != cookiePath {
		t.Errorf("expected active cookies file %q, got %q", cookiePath, got)
	}
	NewVideoEditor().ClearCookiesFile()
	if got := getActiveCookiesFile(); got != "" {
		t.Errorf("expected cleared cookies file to be empty, got %q", got)
	}
}

func TestGetChannelVideosWithDetailsFastScan(t *testing.T) {
	app := NewApp()
	videos, err := app.GetChannelVideosWithDetails("https://www.youtube.com/@Shukyukatana/shorts")
	if err != nil {
		t.Fatalf("GetChannelVideosWithDetails failed: %v", err)
	}
	if len(videos) == 0 {
		t.Fatalf("expected > 0 videos from @Shukyukatana/shorts, got 0")
	}
	t.Logf("Scanned %d videos! First: URL=%s Title=%q View=%d", len(videos), videos[0].URL, videos[0].Title, videos[0].ViewCount)
}
