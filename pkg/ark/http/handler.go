package http

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"io/ioutil"
	"net/http"
	"net/url"
	"os"
	"regexp"
	"strconv"
	"strings"
	"time"

	"go.n16f.net/ark/pkg/ark"
	"go.n16f.net/ark/pkg/ark/base64"
	"go.n16f.net/ark/pkg/ark/json"
	"go.n16f.net/ark/pkg/ark/log"
	"go.n16f.net/ark/pkg/ark/utils"
)

var (
	contextKeyHandler contextKey = struct{}{}

	// Assumes that the hash is SHA1 (40 characters).
	filePathCacheBustingRE = regexp.MustCompile(
		`^(.+)\.(?:[a-z0-9]{40})\.([A-Za-z0-9]{1,5})$`)

	sseNewlines = strings.NewReplacer("\r\n", "\n", "\r", "\n")
)

type Handler struct {
	Log                *log.Logger
	Server             *Server
	Options            *RouteOptions
	Request            *http.Request
	ResponseWriter     http.ResponseWriter
	ResponseController *http.ResponseController

	Method        string
	PathPattern   string
	Query         url.Values
	RouteId       string
	ClientAddress string // optional
	RequestId     string

	process      *ark.Process
	startTime    time.Time
	responseTime *time.Duration
	errorCode    string
}

func (h *Handler) Start(p *ark.Process) error {
	h.Log = p.Log
	h.process = p
	h.startTime = time.Now()

	ctx := h.Request.Context()
	ctx = context.WithValue(ctx, contextKeyHandler, h)
	h.Request = h.Request.WithContext(ctx)

	return nil
}

func (h *Handler) Main() error {
	h.Server.mux.ServeHTTP(h.ResponseWriter, h.Request)
	return nil
}

func (h *Handler) Stop() {
	if !h.ConnectionHijacked() {
		h.onRequestHandled()
	}
}

func (h *Handler) Context() context.Context {
	return h.Request.Context()
}

func (h *Handler) Done() <-chan struct{} {
	return h.Context().Done()
}

func (h *Handler) onRequestHandled() {
	h.responseTime = new(time.Since(h.startTime))

	h.logRequest()
}

func (h *Handler) ConnectionHijacked() bool {
	w := h.ResponseWriter.(*ResponseWriter)
	return w.Hijacked
}

func (h *Handler) ResponseSent() bool {
	w := h.ResponseWriter.(*ResponseWriter)
	return w.Status > 0
}

func (h *Handler) logRequest() {
	if h.Options.DisableAccessLog {
		return
	}

	req := h.Request
	w := h.ResponseWriter.(*ResponseWriter)

	attrs := []any{
		"event", "http_server.request",
		"http.response_time", h.responseTime.Microseconds(),
	}

	if h.errorCode != "" {
		attrs = append(attrs, "error")
		attrs = append(attrs, h.errorCode)
	}

	statusString := "-"
	if w.Status != 0 {
		statusString = strconv.Itoa(w.Status)

		attrs = append(attrs, "http.status")
		attrs = append(attrs, w.Status)
	}

	h.Log.InfoData(attrs, "%s %s %s %s",
		req.Method, utils.EscapeNonPrintable(req.URL.Path), statusString,
		utils.FormatSeconds(h.responseTime.Seconds(), 1))
}

func (h *Handler) HasQueryParameter(name string) bool {
	return h.Query.Has(name)
}

func (h *Handler) QueryParameter(name string) string {
	return h.Query.Get(name)
}

func (h *Handler) Base64QueryParameter(name string) ([]byte, error) {
	encodedValue := h.QueryParameter(name)
	if len(encodedValue) == 0 {
		return nil, nil
	}

	value, err := base64.URLDecode(encodedValue)
	if err != nil {
		err = fmt.Errorf("cannot decode query parameter %q: %w", name, err)
		h.ReplyError(400, "invalid_query_parameter", "%v", err)
		return nil, err
	}

	return value, nil
}

func (h *Handler) Base64QueryParameterString(name string) (string, error) {
	value, err := h.Base64QueryParameter(name)
	if err != nil {
		return "", err
	}

	return string(value), nil
}

func (h *Handler) SSELastEventId() string {
	return h.Request.Header.Get("Last-Event-ID")
}

func (h *Handler) SSEInt64LastEventId() (int64, error) {
	s := h.SSELastEventId()
	if s == "" {
		return 0, nil
	}

	i64, err := strconv.ParseInt(s, 10, 64)
	if err != nil || i64 < 1 {
		err = errors.New("invalid SSE last event id")
		h.ReplyError(400, "invalid_sse_last_event_id", "%v", err)
		return 0, err
	}

	return i64, nil
}

func (h *Handler) AddCookie(cookie *http.Cookie) {
	header := h.ResponseWriter.Header()
	header.Add("Set-Cookie", cookie.String())
}

func (h *Handler) RequestData() ([]byte, error) {
	data, err := ioutil.ReadAll(h.Request.Body)
	if err != nil {
		err = fmt.Errorf("cannot read request body: %w", err)
		h.ReplyInternalError(500, "%v", err)
		return nil, err
	}

	return data, nil
}

func (h *Handler) JSONRequestData(dest any) error {
	data, err := h.RequestData()
	if err != nil {
		return err
	}

	opts := json.DecodingOptions{Strict: true}

	if err := json.DecodeWithOptions(data, dest, opts); err != nil {
		var jsonErrs json.Errors

		if errors.As(err, &jsonErrs) {
			data := JSONErrorData{JSONErrors: jsonErrs}
			h.ReplyErrorData(400, "invalid_request_body", data,
				"invalid request body:\n%v", err)
		} else {
			h.ReplyError(400, "invalid_request_body",
				"invalid request body: %v", err)
		}

		return fmt.Errorf("invalid request body: %w", err)
	}

	return nil
}

func (h *Handler) Reply(status int, r io.Reader) error {
	header := h.ResponseWriter.Header()
	header.Set("X-Request-ID", h.RequestId)

	h.ResponseWriter.WriteHeader(status)

	if r != nil {
		if _, err := io.Copy(h.ResponseWriter, r); err != nil {
			err2 := fmt.Errorf("cannot write response: %w", err)
			h.Log.Error("%v", err2)
			return err2
		}
	}

	return nil
}

func (h *Handler) ReplyEmpty(status int) error {
	return h.Reply(status, nil)
}

func (h *Handler) ReplyRedirect(status int, uri string) error {
	header := h.ResponseWriter.Header()
	header.Set("Location", uri)

	return h.Reply(status, nil)
}

func (h *Handler) ReplyText(status int, body string) error {
	header := h.ResponseWriter.Header()
	header.Set("Content-Type", "text/plain;charset=UTF-8")

	return h.Reply(status, strings.NewReader(body))
}

type Template interface {
	ExecuteTemplate(io.Writer, string, any) error
}

func (h *Handler) ReplyTemplate(
	status int, tpl Template, name string, data any,
) error {
	header := h.ResponseWriter.Header()
	header.Set("Content-Type", "text/html;charset=UTF-8")

	var buf bytes.Buffer
	if err := tpl.ExecuteTemplate(&buf, name, data); err != nil {
		err2 := fmt.Errorf("cannot render template: %w", err)
		h.ReplyInternalError(500, "%v", err2)
		return err2
	}

	return h.Reply(status, &buf)
}

func (h *Handler) ReplyJSON(status int, value any) error {
	header := h.ResponseWriter.Header()
	header.Set("Content-Type", "application/json")

	var buf bytes.Buffer

	opts := json.EncodingOptions{Indent: true}

	if err := json.EncodeToWithOptions(value, &buf, opts); err != nil {
		err2 := fmt.Errorf("cannot encode JSON data: %w", err)
		h.Log.Error("%v", err2)
		return err2
	}

	buf.WriteByte('\n')

	return h.Reply(status, &buf)
}

func (h *Handler) ReplyJSONFast(status int, value any) error {
	header := h.ResponseWriter.Header()
	header.Set("Content-Type", "application/json")

	if err := h.Reply(status, nil); err != nil {
		return err
	}

	if err := json.EncodeTo(value, h.ResponseWriter); err != nil {
		err2 := fmt.Errorf("cannot write JSON response: %w", err)
		h.Log.Error("%v", err2)
		return err2
	}

	return nil
}

func (h *Handler) ReplyError(status int, code, format string, args ...any) {
	h.ReplyErrorData(status, code, nil, format, args...)
}

func (h *Handler) ReplyErrorData(
	status int, code string, data ErrorData, format string, args ...any,
) {
	h.errorCode = code

	msg := fmt.Sprintf(format, args...)

	attrs := []any{
		"error", code,
		"status", status,
	}
	h.Log.ErrorData(attrs, "error: %s", msg)

	h.Server.Cfg.ErrorHandler(h, status, code, msg, data)
}

func (h *Handler) ReplyInternalError(status int, format string, args ...any) {
	msg := fmt.Sprintf(format, args...)

	if !h.Server.Cfg.ShowInternalErrors {
		msg = "internal error"
	}

	h.ReplyError(status, "internal_error", "%s", msg)
}

func (h *Handler) ReplyNotImplemented(feature string) {
	h.ReplyError(501, "not_implemented", "%s not implemented", feature)
}

func (h *Handler) ReplyFile(filePath string) {
	matches := filePathCacheBustingRE.FindAllStringSubmatch(filePath, -1)
	if len(matches) == 1 {
		groups := matches[0][1:]
		filePath = groups[0] + "." + groups[1]
	}

	info, err := os.Stat(filePath)
	if err != nil {
		if errors.Is(err, fs.ErrNotExist) {
			h.ReplyError(404, "file_not_found", "file not found")
			return
		}

		h.ReplyInternalError(500, "cannot stat %q: %v", filePath, err)
		return
	}

	if !info.Mode().IsRegular() {
		h.ReplyError(400, "non_regular_file", "file is not a regular file")
		return
	}

	modTime := info.ModTime()

	body, err := os.Open(filePath)
	if err != nil {
		if errors.Is(err, fs.ErrNotExist) {
			h.ReplyError(404, "file_not_found", "file not found")
			return
		}

		h.ReplyInternalError(500, "cannot open %q: %v", filePath, err)
		return
	}
	defer body.Close()

	// We have to set the request id here: it is the only reply function that
	// does not use the Reply method.

	header := h.ResponseWriter.Header()
	header.Set("X-Request-ID", h.RequestId)

	http.ServeContent(h.ResponseWriter, h.Request, filePath, modTime, body)
}

func (h *Handler) WriteJSONLine(value any) error {
	if err := json.EncodeTo(value, h.ResponseWriter); err != nil {
		err2 := fmt.Errorf("cannot write JSON data: %w", err)
		h.Log.Error("%v", err2)
		return err2
	}

	if _, err := h.ResponseWriter.Write([]byte{'\n'}); err != nil {
		err2 := fmt.Errorf("cannot write data: %w", err)
		h.Log.Error("%v", err2)
		return err2
	}

	return h.Flush()
}

func (h *Handler) Flush() error {
	if err := h.ResponseController.Flush(); err != nil {
		err2 := fmt.Errorf("cannot flush: %w", err)
		h.Log.Error("%v", err2)
		return err2
	}

	return nil
}

func (h *Handler) SetReadTimeout(delay time.Duration) {
	h.SetReadDeadline(time.Now().Add(delay))
}

func (h *Handler) SetReadDeadline(deadline time.Time) {
	h.ResponseController.SetReadDeadline(deadline)
}

func (h *Handler) SetWriteTimeout(delay time.Duration) {
	h.SetWriteDeadline(time.Now().Add(delay))
}

func (h *Handler) SetWriteDeadline(deadline time.Time) {
	h.ResponseController.SetWriteDeadline(deadline)
}

func (h *Handler) ReplySSE() error {
	header := h.ResponseWriter.Header()
	header.Set("Content-Type", "text/event-stream")
	header.Set("Cache-Control", "no-cache")

	// Note that in Javascript, EventSource treats any non-200 status as an
	// error, including other 2xx status codes.
	if err := h.Reply(200, nil); err != nil {
		return err
	}

	return h.Flush()
}

func (h *Handler) WriteSSE(id, event, data string) error {
	var buf bytes.Buffer

	if id != "" {
		buf.WriteString("id: ")
		buf.WriteString(id)
		buf.WriteByte('\n')
	}

	if event != "" {
		buf.WriteString("event: ")
		buf.WriteString(event)
		buf.WriteByte('\n')
	}

	data = strings.TrimRight(data, "\r\n")
	lines := strings.SplitSeq(sseNewlines.Replace(data), "\n")
	for line := range lines {
		buf.WriteString("data: ")
		buf.WriteString(strings.TrimRight(line, "\r"))
		buf.WriteByte('\n')
	}

	buf.WriteByte('\n')

	if _, err := io.Copy(h.ResponseWriter, &buf); err != nil {
		err2 := fmt.Errorf("cannot write data: %w", err)
		h.Log.Error("%v", err2)
		return err2
	}

	return h.Flush()
}

func (h *Handler) WriteSSEComment(comment string) error {
	line := ": " + comment + "\n"
	if _, err := h.ResponseWriter.Write([]byte(line)); err != nil {
		err2 := fmt.Errorf("cannot write data: %w", err)
		h.Log.Error("%v", err2)
		return err2
	}

	return h.Flush()
}

func (h *Handler) WriteJSONSSE(id, event string, value any) error {
	data, err := json.Encode(value)
	if err != nil {
		err2 := fmt.Errorf("cannot encode JSON event data: %v", err)
		h.Log.Error("%v", err2)
		return err2
	}

	return h.WriteSSE(id, event, string(data))
}

func (h *Handler) WriteSSEError(code, format string, args ...any) error {
	msg := strings.TrimRight(fmt.Sprintf(format, args...), "\n")
	err := JSONError{Code: code, Message: msg}
	return h.WriteJSONSSE("", "ark.error", &err)
}

func (h *Handler) WriteSSEInternalError(format string, args ...any) error {
	msg := strings.TrimRight(fmt.Sprintf(format, args...), "\n")
	h.Log.Error("internal error: %s", msg)

	if !h.Server.Cfg.ShowInternalErrors {
		msg = "internal error"
	}

	err := JSONError{Code: "internal_error", Message: msg}
	return h.WriteJSONSSE("", "ark.error", &err)
}
