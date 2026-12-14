//go:build !js

package main

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"time"
)

// GitHub — минимальный клиент Contents API для одного репозитория.
type GitHub struct {
	api, repo, branch, token string
	client                   *http.Client
	// Expires — срок действия токена из заголовка ответа GitHub (у fine-grained токенов он есть всегда).
	Expires time.Time
}

func NewGitHub(api, repo, branch, token string) *GitHub {
	return &GitHub{api: api, repo: repo, branch: branch, token: token, client: &http.Client{Timeout: 30 * time.Second}}
}

func (g *GitHub) do(ctx context.Context, method, path string, payload any, out any) error {
	var body io.Reader
	if payload != nil {
		b, err := json.Marshal(payload)
		if err != nil {
			return err
		}
		body = bytes.NewReader(b)
	}
	url := fmt.Sprintf("%s/repos/%s/contents/%s", g.api, g.repo, path)
	if method == http.MethodGet {
		url += "?ref=" + g.branch
	}
	req, err := http.NewRequestWithContext(ctx, method, url, body)
	if err != nil {
		return err
	}
	req.Header.Set("Authorization", "Bearer "+g.token)
	req.Header.Set("Accept", "application/vnd.github+json")
	req.Header.Set("X-GitHub-Api-Version", "2022-11-28")
	resp, err := g.client.Do(req)
	if err != nil {
		return fmt.Errorf("github %s %s: %s", method, path, redact(err.Error()))
	}
	defer resp.Body.Close()
	raw, _ := io.ReadAll(io.LimitReader(resp.Body, 5<<20))
	if h := resp.Header.Get("GitHub-Authentication-Token-Expiration"); h != "" {
		for _, layout := range []string{"2006-01-02 15:04:05 MST", "2006-01-02 15:04:05 -0700"} {
			if t, err := time.Parse(layout, h); err == nil {
				g.Expires = t
				break
			}
		}
	}
	if resp.StatusCode == http.StatusNotFound {
		return errNotFound
	}
	if resp.StatusCode == http.StatusUnauthorized {
		return errAuth
	}
	if resp.StatusCode >= 300 {
		return fmt.Errorf("github %s %s: HTTP %d: %s", method, path, resp.StatusCode, redact(truncate(string(raw), 200)))
	}
	if out != nil {
		return json.Unmarshal(raw, out)
	}
	return nil
}

type ghFile struct {
	SHA     string `json:"sha"`
	Content string `json:"content"`
}

// Get возвращает содержимое файла и его sha; errNotFound, если файла нет.
func (g *GitHub) Get(ctx context.Context, path string) (string, string, error) {
	var f ghFile
	if err := g.do(ctx, http.MethodGet, path, nil, &f); err != nil {
		return "", "", err
	}
	data, err := base64.StdEncoding.DecodeString(stripNewlines(f.Content))
	return string(data), f.SHA, err
}

// List возвращает содержимое каталога; errNotFound, если каталога нет.
func (g *GitHub) List(ctx context.Context, path string) ([]ghEntry, error) {
	var e []ghEntry
	err := g.do(ctx, http.MethodGet, path, nil, &e)
	return e, err
}

// Put создаёт или обновляет файл. Если содержимое не изменилось — ничего не делает.
func (g *GitHub) Put(ctx context.Context, path, content, message string) error {
	old, sha, err := g.Get(ctx, path)
	if err != nil && !errors.Is(err, errNotFound) {
		return err
	}
	if err == nil && old == content {
		return nil
	}
	p := map[string]any{"message": message, "branch": g.branch,
		"content": base64.StdEncoding.EncodeToString([]byte(content))}
	if sha != "" {
		p["sha"] = sha
	}
	return g.do(ctx, http.MethodPut, path, p, nil)
}

// Delete удаляет файл; отсутствие файла не ошибка.
func (g *GitHub) Delete(ctx context.Context, path, message string) error {
	_, sha, err := g.Get(ctx, path)
	if errors.Is(err, errNotFound) {
		return nil
	}
	if err != nil {
		return err
	}
	return g.do(ctx, http.MethodDelete, path, map[string]any{"message": message, "branch": g.branch, "sha": sha}, nil)
}

func (g *GitHub) ExpiresAt() time.Time { return g.Expires }
