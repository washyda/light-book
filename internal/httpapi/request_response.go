package httpapi

import (
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"mime"
	"net/http"
	"strconv"
	"strings"
)

func takeUpload(w http.ResponseWriter, slots chan struct{}) bool {
	select {
	case slots <- struct{}{}:
		return true
	default:
		w.Header().Set("Retry-After", "10")
		writeError(w, http.StatusTooManyRequests, "导入正在处理，请稍后重试")
		return false
	}
}

func queryInt(raw string, fallback, max int) (int, error) {
	if raw == "" {
		return fallback, nil
	}
	v, err := strconv.Atoi(raw)
	if err != nil || v < 1 || v > max {
		return 0, errors.New("invalid number")
	}
	return v, nil
}

func hasMediaType(r *http.Request, want string) bool {
	ct, _, err := mime.ParseMediaType(r.Header.Get("Content-Type"))
	return err == nil && ct == want
}

func body(w http.ResponseWriter, r *http.Request, limit int64) ([]byte, bool) {
	if !hasMediaType(r, "application/json") {
		writeError(w, http.StatusUnsupportedMediaType, "请使用 application/json 请求体")
		return nil, false
	}
	b, err := io.ReadAll(http.MaxBytesReader(w, r.Body, limit))
	var tooLarge *http.MaxBytesError
	switch {
	case errors.As(err, &tooLarge):
		writeError(w, 413, "请求体超过允许大小")
	case err != nil:
		writeError(w, 400, "无法读取请求体")
	default:
		return b, true
	}
	return nil, false
}

func readInput(w http.ResponseWriter, r *http.Request, to any, limit int64) bool {
	if !hasMediaType(r, "application/json") {
		writeError(w, http.StatusUnsupportedMediaType, "请以 application/json 发送 JSON")
		return false
	}
	raw, ok := body(w, r, limit)
	if !ok {
		return false
	}
	if err := json.Unmarshal(raw, to); err != nil || strings.TrimSpace(string(raw)) == "null" {
		writeError(w, 400, "无法解析 JSON 对象")
		return false
	}
	return true
}

func writeError(w http.ResponseWriter, status int, message string) {
	writeJSON(w, status, map[string]string{"error": message})
}

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(status)
	if err := json.NewEncoder(w).Encode(v); err != nil {
		slog.Debug("响应未能发送", "error", err)
	}
}
