package main

import (
	"context"
	"errors"
	"log"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"syscall"
	"time"
)

const maxVideoBytes = 45 * 1024 * 1024

var videoID = regexp.MustCompile(`^[A-Za-z0-9_-]{11}$`)
var diagnosticURL = regexp.MustCompile(`(?i)https?://\S+`)

func youtubeVideoURL(text string) string {
	parsed, err := url.Parse(strings.TrimSpace(text))
	if err != nil || parsed.User != nil || (parsed.Scheme != "https" && parsed.Scheme != "http") {
		return ""
	}

	var id string
	switch strings.ToLower(parsed.Host) {
	case "youtu.be":
		id = strings.TrimPrefix(parsed.Path, "/")
	case "youtube.com", "www.youtube.com", "m.youtube.com":
		switch {
		case parsed.Path == "/watch":
			id = parsed.Query().Get("v")
		case strings.HasPrefix(parsed.Path, "/shorts/"),
			strings.HasPrefix(parsed.Path, "/live/"),
			strings.HasPrefix(parsed.Path, "/embed/"):
			_, id, _ = strings.Cut(strings.TrimPrefix(parsed.Path, "/"), "/")
		}
	}

	if !videoID.MatchString(id) {
		return ""
	}
	return "https://www.youtube.com/watch?v=" + id
}

func downloadVideo(ctx context.Context, videoURL, directory string) (string, error) {
	ctx, cancel := context.WithTimeout(ctx, 3*time.Minute)
	defer cancel()

	cmd := exec.CommandContext(ctx, "yt-dlp",
		"--ignore-config", "--quiet", "--no-progress", "--no-playlist",
		"--socket-timeout", "15", "--retries", "2", "--fragment-retries", "2",
		"--match-filter", "!is_live & !is_upcoming",
		"--max-filesize", strconv.Itoa(maxVideoBytes),
		"--format", "b[ext=mp4][height<=480][filesize<=?45M]/bv[ext=mp4][height<=480][filesize<=?43M]+ba[ext=m4a][filesize<=?2M]",
		"--merge-output-format", "mp4",
		"--output", filepath.Join(directory, "video.%(ext)s"),
		"--", videoURL,
	)
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	cmd.Cancel = func() error {
		err := syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL)
		if errors.Is(err, syscall.ESRCH) {
			return os.ErrProcessDone
		}
		return err
	}
	cmd.WaitDelay = 2 * time.Second

	diagnostics, err := cmd.CombinedOutput()
	if errors.Is(ctx.Err(), context.DeadlineExceeded) {
		logDownloadFailure("timeout", ctx.Err(), diagnostics)
		return "", errors.New("Скачивание заняло слишком много времени.")
	}
	if err != nil {
		if !errors.Is(ctx.Err(), context.Canceled) {
			logDownloadFailure("process_failed", err, diagnostics)
		}
		details := strings.ToLower(string(diagnostics))
		switch {
		case errors.Is(err, exec.ErrNotFound):
			return "", errors.New("На сервере не найден yt-dlp.")
		case strings.Contains(details, "not a bot"), strings.Contains(details, "http error 429"),
			strings.Contains(details, "http error 403"):
			return "", errors.New("YouTube отклонил запрос с этого сервера. Попробуй позже.")
		case strings.Contains(details, "requested format is not available"):
			return "", errors.New("Для этого ролика не удалось подобрать MP4 до 480p и 45 МБ.")
		default:
			return "", errors.New("Не удалось скачать видео. Проверь, что оно доступно по ссылке.")
		}
	}

	path := filepath.Join(directory, "video.mp4")
	info, err := os.Stat(path)
	if err != nil || !info.Mode().IsRegular() || info.Size() == 0 {
		logDownloadFailure("missing_or_empty_output", err, diagnostics)
		return "", errors.New("Видео недоступно, превышает лимит или ещё идёт в прямом эфире.")
	}
	if info.Size() > maxVideoBytes {
		log.Printf("yt-dlp: скачанный файл превышает лимит (size_bytes=%d limit_bytes=%d)", info.Size(), maxVideoBytes)
		return "", errors.New("Видео больше 45 МБ. Попробуй ролик покороче.")
	}
	return path, nil
}

func logDownloadFailure(reason string, err error, diagnostics []byte) {
	output := diagnosticURL.ReplaceAllString(strings.TrimSpace(string(diagnostics)), "[URL]")
	if token := strings.TrimSpace(os.Getenv("TELEGRAM_BOT_TOKEN")); token != "" {
		output = strings.ReplaceAll(output, token, "[TOKEN]")
	}
	const maxOutputBytes = 2000
	if len(output) > maxOutputBytes {
		output = "…" + output[len(output)-maxOutputBytes:]
	}
	if err == nil {
		log.Printf("yt-dlp: reason=%s output=%q", reason, output)
		return
	}
	log.Printf("yt-dlp: reason=%s error=%q output=%q", reason, err, output)
}
