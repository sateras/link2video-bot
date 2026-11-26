package main

import (
	"context"
	"errors"
	"fmt"
	"log"
	"net/http"
	"os"
	"os/signal"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"
)

const intro = "Пришли ссылку на видео с YouTube. Отправлю ролик файлом MP4 до 45 МБ."

func main() {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	if err := run(ctx); err != nil {
		log.Print(err)
		os.Exit(1)
	}
}

func run(ctx context.Context) error {
	token := strings.TrimSpace(os.Getenv("TELEGRAM_BOT_TOKEN"))
	if token == "" {
		return errors.New("укажи TELEGRAM_BOT_TOKEN в переменных окружения")
	}
	allowed, err := allowedUsers(os.Getenv("ALLOWED_USER_IDS"))
	if err != nil {
		return err
	}

	bot := telegram{
		baseURL: "https://api.telegram.org/bot" + token + "/",
		client:  &http.Client{Timeout: 130 * time.Second},
	}
	if err := bot.call(ctx, "getMe", nil, nil); err != nil {
		return fmt.Errorf("проверка токена: %w", err)
	}
	log.Print("Бот запущен")

	slot := make(chan struct{}, 1)
	var downloads sync.WaitGroup
	defer downloads.Wait()
	offset := int64(0)
	for ctx.Err() == nil {
		updates, err := bot.updates(ctx, offset)
		if err != nil {
			if ctx.Err() != nil {
				break
			}
			log.Print(err)
			select {
			case <-ctx.Done():
			case <-time.After(3 * time.Second):
			}
			continue
		}

		for _, update := range updates {
			offset = update.ID + 1
			msg := update.Message
			if msg == nil || msg.Chat.Type != "private" || msg.Text == "" {
				continue
			}
			if len(allowed) != 0 && !allowed[msg.From.ID] {
				continue
			}

			text := strings.TrimSpace(msg.Text)
			switch text {
			case "/start", "/help":
				bot.reply(ctx, msg.Chat.ID, intro)
				continue
			}
			videoURL := youtubeVideoURL(text)
			if videoURL == "" {
				bot.reply(ctx, msg.Chat.ID, "Пришли одну ссылку на конкретное видео с YouTube.")
				continue
			}
			select {
			case slot <- struct{}{}:
				downloads.Go(func() {
					defer func() { <-slot }()
					bot.deliverVideo(ctx, msg.Chat.ID, videoURL)
				})
			default:
				bot.reply(ctx, msg.Chat.ID, "Сейчас скачиваю другое видео. Попробуй через минуту.")
			}
		}
	}
	return nil
}

func (b telegram) deliverVideo(ctx context.Context, chatID int64, videoURL string) {
	b.reply(ctx, chatID, "Скачиваю видео…")
	directory, err := os.MkdirTemp("", "link2video-")
	if err != nil {
		log.Print("Не удалось создать папку для видео")
		b.reply(ctx, chatID, "Не удалось подготовить файл. Попробуй позже.")
		return
	}
	defer os.RemoveAll(directory)

	path, err := downloadVideo(ctx, videoURL, directory)
	if ctx.Err() != nil {
		return
	}
	if err != nil {
		b.reply(ctx, chatID, err.Error())
		return
	}

	if err := b.sendDocument(ctx, chatID, path); err != nil && ctx.Err() == nil {
		log.Print(err)
		b.reply(ctx, chatID, "Не удалось отправить файл. Попробуй позже.")
	}
}

func allowedUsers(value string) (map[int64]bool, error) {
	allowed := make(map[int64]bool)
	if strings.TrimSpace(value) == "" {
		return allowed, nil
	}
	for _, item := range strings.Split(value, ",") {
		id, err := strconv.ParseInt(strings.TrimSpace(item), 10, 64)
		if err != nil || id <= 0 {
			return nil, errors.New("ALLOWED_USER_IDS должен содержать числовые ID через запятую")
		}
		allowed[id] = true
	}
	return allowed, nil
}
