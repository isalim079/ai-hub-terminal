package main

import (
	"bytes"
	"encoding/base64"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"unicode/utf8"
)

const maxAttachmentBytes = 5 << 20
const maxTextAttachmentBytes = 128 << 10

type attachment struct {
	name, mime string
	data       []byte
}

func (a attachment) image() bool { return a.mime != "text/plain" }

func attachmentPath(path, project string) string {
	path = strings.TrimSpace(path)
	if len(path) > 1 && (path[0] == '"' && path[len(path)-1] == '"' || path[0] == '\'' && path[len(path)-1] == '\'') {
		path = path[1 : len(path)-1]
	}
	if strings.HasPrefix(path, "~/") {
		if home, err := os.UserHomeDir(); err == nil {
			path = filepath.Join(home, path[2:])
		}
	}
	if !filepath.IsAbs(path) {
		path = filepath.Join(project, path)
	}
	return path
}

func attachmentMIME(data []byte) string {
	switch {
	case bytes.HasPrefix(data, []byte("\x89PNG\r\n\x1a\n")):
		return "image/png"
	case bytes.HasPrefix(data, []byte("\xff\xd8\xff")):
		return "image/jpeg"
	case bytes.HasPrefix(data, []byte("GIF87a")), bytes.HasPrefix(data, []byte("GIF89a")):
		return "image/gif"
	case len(data) >= 12 && string(data[:4]) == "RIFF" && string(data[8:12]) == "WEBP":
		return "image/webp"
	}
	return "text/plain"
}

func loadAttachment(path string) (attachment, error) {
	fi, err := os.Stat(path)
	if err != nil || !fi.Mode().IsRegular() {
		return attachment{}, errors.New("attachment must be a readable regular file")
	}
	if fi.Size() > maxAttachmentBytes {
		return attachment{}, errors.New("attachment exceeds 5 MiB")
	}
	f, err := os.Open(path)
	if err != nil {
		return attachment{}, errors.New("could not open attachment")
	}
	defer f.Close()
	data, err := io.ReadAll(io.LimitReader(f, maxAttachmentBytes+1))
	if err != nil || len(data) == 0 || len(data) > maxAttachmentBytes {
		return attachment{}, errors.New("could not read a non-empty attachment under 5 MiB")
	}
	mime := attachmentMIME(data)
	switch mime {
	case "image/png", "image/jpeg", "image/gif", "image/webp":
	default:
		if len(data) > maxTextAttachmentBytes || !utf8.Valid(data) || bytes.IndexByte(data, 0) >= 0 {
			return attachment{}, errors.New("choose a PNG, JPEG, GIF, WebP or UTF-8 text file up to 128 KiB")
		}
		mime = "text/plain"
	}
	return attachment{name: clean(filepath.Base(path)), mime: mime, data: data}, nil
}

func (h *hub) addAttachment(path string) bool {
	if len(h.attachments) >= 4 {
		h.print("Remove an attachment with /detach before adding another.\n")
		return false
	}
	if strings.TrimSpace(path) == "" {
		return false
	}
	a, err := loadAttachment(attachmentPath(path, h.disk.project))
	if err != nil {
		h.print("Could not attach file. %s.\n", err)
		return false
	}
	h.attachments = append(h.attachments, a)
	if h.screen == nil {
		h.print("Attached %s\n", a.name)
	}
	return true
}

func (h *hub) detach() {
	rows := make([]string, 0, len(h.attachments))
	for i, a := range h.attachments {
		rows = append(rows, fmt.Sprintf("%d. %s", i+1, a.name))
	}
	if len(rows) == 0 {
		h.print("There are no attachments in this draft.\n")
		return
	}
	if i := h.pick("Remove attachment", rows); i >= 0 {
		copy(h.attachments[i:], h.attachments[i+1:])
		h.attachments[len(h.attachments)-1] = attachment{}
		h.attachments = h.attachments[:len(h.attachments)-1]
	}
}

func (h *hub) pasteImage(text string) bool {
	text = strings.TrimSpace(text)
	if strings.ContainsAny(text, "\r\n") {
		return false
	}
	path := attachmentPath(text, h.disk.project)
	switch strings.ToLower(filepath.Ext(path)) {
	case ".png", ".jpg", ".jpeg", ".gif", ".webp":
		if fi, err := os.Stat(path); err == nil && fi.Mode().IsRegular() {
			return h.addAttachment(text)
		}
	}
	return false
}

func turnContent(prompt string, attachments []attachment, images bool) ([]fields, error) {
	blocks := []fields{{"type": "text", "text": prompt}}
	for _, a := range attachments {
		if !a.image() {
			blocks = append(blocks, fields{"type": "text", "text": fmt.Sprintf("Attachment %q:\n%s", a.name, a.data)})
			continue
		}
		if !images {
			return nil, errors.New("this session did not advertise image input. Switch models or use /detach")
		}
		blocks = append(blocks, fields{"type": "image", "mimeType": a.mime, "data": base64.StdEncoding.EncodeToString(a.data)})
	}
	return blocks, nil
}
