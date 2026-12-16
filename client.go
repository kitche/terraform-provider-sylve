package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"sync"
	"time"
)

type sylveClient struct {
	base                                string
	http                                *http.Client
	authMu                              sync.Mutex
	token, username, password, authType string
	staticToken                         bool
}

type apiEnvelope[T any] struct {
	Status  string `json:"status"`
	Message string `json:"message"`
	Error   string `json:"error"`
	Data    T      `json:"data"`
}

type apiError struct {
	code    int
	message string
	detail  string
}

func (e *apiError) Error() string {
	return fmt.Sprintf("Sylve HTTP %d: %s (%s)", e.code, e.message, e.detail)
}

func vmMissing(err error) bool { return guestMissing(err, "vm") }

func guestMissing(err error, guest string) bool {
	var api *apiError
	return errors.As(err, &api) && api.code == http.StatusNotFound && api.message == guest+"_not_found"
}

func (c *sylveClient) bearer(ctx context.Context) (string, error) {
	c.authMu.Lock()
	defer c.authMu.Unlock()
	if c.token != "" {
		return c.token, nil
	}
	var result struct {
		Token string `json:"token"`
	}
	input := map[string]string{"username": c.username, "password": c.password, "authType": c.authType}
	if err := c.request(ctx, "", http.MethodPost, "/auth/login", input, &result); err != nil {
		// Login responses are excluded from diagnostics to keep credentials private.
		return "", errors.New("Sylve login failed. Check the endpoint, certificate, credentials, and authentication realm, or use a bearer token.")
	}
	if result.Token == "" {
		return "", errors.New("Sylve login returned no token")
	}
	c.token = result.Token
	return c.token, nil
}

func (c *sylveClient) call(ctx context.Context, method, path string, input, output any) error {
	token, err := c.bearer(ctx)
	if err != nil {
		return err
	}
	err = c.request(ctx, token, method, path, input, output)
	var api *apiError
	if method != http.MethodGet || c.staticToken || !errors.As(err, &api) || api.code != http.StatusUnauthorized {
		return err
	}
	// Credential-based sessions may expire during a long plan. Re-authenticate
	// and replay only idempotent GETs; mutations are never retried implicitly.
	c.authMu.Lock()
	if c.token == token {
		c.token = ""
	}
	c.authMu.Unlock()
	token, err = c.bearer(ctx)
	if err != nil {
		return err
	}
	return c.request(ctx, token, method, path, input, output)
}

func requestTimeout(method, path string) time.Duration {
	if method == http.MethodPost && path == "/auth/login" {
		return 45 * time.Second
	}
	switch method {
	case http.MethodGet, http.MethodHead:
		return 45 * time.Second
	case http.MethodPut, http.MethodPatch:
		return 2 * time.Minute
	case http.MethodPost, http.MethodDelete:
		return 30 * time.Minute
	default:
		return 45 * time.Second
	}
}

func (c *sylveClient) request(ctx context.Context, token, method, path string, input, output any) error {
	ctx, cancel := context.WithTimeout(ctx, requestTimeout(method, path))
	defer cancel()
	var body io.Reader
	if input != nil {
		data, err := json.Marshal(input)
		if err != nil {
			return err
		}
		body = bytes.NewReader(data)
	}
	req, err := http.NewRequestWithContext(ctx, method, c.base+path, body)
	if err != nil {
		return err
	}
	req.Header.Set("Accept", "application/json")
	req.Header.Set("User-Agent", "terraform-provider-sylve/"+providerVersion)
	if input != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	res, err := c.http.Do(req)
	if err != nil {
		return err
	}
	defer res.Body.Close()
	if res.StatusCode == http.StatusNoContent {
		if output != nil {
			return errors.New("Sylve response is missing data")
		}
		return nil
	}

	var envelope apiEnvelope[json.RawMessage]
	decodeErr := json.NewDecoder(io.LimitReader(res.Body, 32<<20)).Decode(&envelope)
	if res.StatusCode < 200 || res.StatusCode >= 300 || envelope.Status == "error" {
		return &apiError{res.StatusCode, envelope.Message, envelope.Error}
	}
	if decodeErr != nil {
		return fmt.Errorf("decode Sylve response: %w", decodeErr)
	}
	if envelope.Status != "success" {
		return fmt.Errorf("unexpected Sylve response status %q", envelope.Status)
	}
	if output != nil {
		if len(envelope.Data) == 0 || string(envelope.Data) == "null" {
			return errors.New("Sylve response is missing data")
		}
		return json.Unmarshal(envelope.Data, output)
	}
	return nil
}

func (c *sylveClient) waitTask(ctx context.Context, id int64, guestType string, guestID int64, action string) error {
	if id <= 0 {
		return errors.New("Sylve returned no lifecycle task ID")
	}
	ticker := time.NewTicker(time.Second)
	defer ticker.Stop()
	for {
		var task struct {
			ID        int64  `json:"id"`
			GuestType string `json:"guestType"`
			GuestID   int64  `json:"guestId"`
			Action    string `json:"action"`
			Status    string `json:"status"`
			Error     string `json:"error"`
		}
		if err := c.call(ctx, http.MethodGet, fmt.Sprintf("/tasks/lifecycle/%d", id), nil, &task); err != nil {
			return fmt.Errorf("read Sylve task %d: %w", id, err)
		}
		if task.ID != id || task.GuestType != guestType || task.GuestID != guestID || task.Action != action {
			return fmt.Errorf("Sylve task %d does not match the requested operation", id)
		}
		switch task.Status {
		case "success":
			return nil
		case "failed":
			return fmt.Errorf("Sylve task %d failed: %s", id, task.Error)
		case "queued", "running":
		default:
			return fmt.Errorf("Sylve task %d has unexpected status %q", id, task.Status)
		}
		select {
		case <-ctx.Done():
			return fmt.Errorf("wait for Sylve task %d: %w", id, ctx.Err())
		case <-ticker.C:
		}
	}
}
