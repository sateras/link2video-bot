package main

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"log"
	"mime/multipart"
	"net/http"
	"os"
	"strconv"
)

type telegram struct {
	baseURL string
	client  *http.Client
}

type update struct {
	ID      int64    `json:"update_id"`
	Message *message `json:"message"`
}

type message struct {
	Text string `json:"text"`
	Chat struct {
		ID   int64  `json:"id"`
		Type string `json:"type"`
	} `json:"chat"`
	From struct {
		ID int64 `json:"id"`
	} `json:"from"`
}

func (b telegram) updates(ctx context.Context, offset int64) ([]update, error) {
	params := map[string]any{
		"offset": offset, "timeout": 30, "allowed_updates": []string{"message"},
	}
	var result []update
	err := b.call(ctx, "getUpdates", params, &result)
	return result, err
}

func (b telegram) reply(ctx context.Context, chatID int64, text string) {
	params := map[string]any{"chat_id": chatID, "text": text}
	if err := b.call(ctx, "sendMessage", params, nil); err != nil && ctx.Err() == nil {
		log.Print(err)
	}
}

func (b telegram) call(ctx context.Context, method string, params any, result any) error {
	if params == nil {
		params = struct{}{}
	}
	body, err := json.Marshal(params)
	if err != nil {
		return err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, b.baseURL+method, bytes.NewReader(body))
	if err != nil {
		return fmt.Errorf("Telegram %s: не удалось создать запрос", method)
	}
	req.Header.Set("Content-Type", "application/json")
	return b.send(req, method, result)
}

func (b telegram) sendDocument(ctx context.Context, chatID int64, path string) error {
	file, err := os.Open(path)
	if err != nil {
		return err
	}
	defer file.Close()
	info, err := file.Stat()
	if err != nil {
		return err
	}

	var framing bytes.Buffer
	form := multipart.NewWriter(&framing)
	if err := form.WriteField("chat_id", strconv.FormatInt(chatID, 10)); err != nil {
		return err
	}
	if _, err := form.CreateFormFile("document", "video.mp4"); err != nil {
		return err
	}
	fileOffset := framing.Len()
	if err := form.Close(); err != nil {
		return err
	}
	header, trailer := framing.Bytes()[:fileOffset], framing.Bytes()[fileOffset:]
	body := io.MultiReader(bytes.NewReader(header), file, bytes.NewReader(trailer))

	const method = "sendDocument"
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, b.baseURL+method, body)
	if err != nil {
		return fmt.Errorf("Telegram %s: не удалось создать запрос", method)
	}
	req.ContentLength = int64(framing.Len()) + info.Size()
	req.Header.Set("Content-Type", form.FormDataContentType())
	return b.send(req, method, nil)
}

func (b telegram) send(req *http.Request, method string, result any) error {
	response, err := b.client.Do(req)
	if err != nil {
		// Ошибка HTTP-клиента может содержать URL с токеном.
		if req.Context().Err() != nil {
			return req.Context().Err()
		}
		return fmt.Errorf("Telegram %s: ошибка соединения", method)
	}
	defer response.Body.Close()
	if response.StatusCode != http.StatusOK {
		return fmt.Errorf("Telegram %s: HTTP %d", method, response.StatusCode)
	}

	var envelope struct {
		OK     bool            `json:"ok"`
		Result json.RawMessage `json:"result"`
	}
	if err := json.NewDecoder(io.LimitReader(response.Body, 4<<20)).Decode(&envelope); err != nil {
		return fmt.Errorf("Telegram %s: некорректный ответ", method)
	}
	if !envelope.OK {
		return fmt.Errorf("Telegram %s: запрос отклонён", method)
	}
	if result != nil {
		return json.Unmarshal(envelope.Result, result)
	}
	return nil
}
