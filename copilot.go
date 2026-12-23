package main

import (
	"bufio"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"strconv"
	"strings"
)

// Copilot's SDK server uses Content-Length framing on stdio. ACP uses
// newline-delimited JSON and remains the transport for chat.
type copilotFrames struct {
	in  *bufio.Reader
	out io.Writer
}

func (f *copilotFrames) Encode(v any) error {
	body, err := json.Marshal(v)
	if err != nil {
		return err
	}
	if _, err = fmt.Fprintf(f.out, "Content-Length: %d\r\n\r\n", len(body)); err != nil {
		return err
	}
	_, err = f.out.Write(body)
	return err
}

func (f *copilotFrames) Decode(v any) error {
	const maxFrame = 16 << 20
	length := 0
	for {
		line, err := f.in.ReadSlice('\n')
		if err != nil {
			return err
		}
		header := strings.TrimSpace(string(line))
		if header == "" {
			break
		}
		key, value, ok := strings.Cut(header, ":")
		if ok && strings.EqualFold(key, "Content-Length") {
			length, err = strconv.Atoi(strings.TrimSpace(value))
			if err != nil || length <= 0 || length > maxFrame {
				return fmt.Errorf("invalid Copilot response length")
			}
		}
	}
	if length == 0 {
		return fmt.Errorf("Copilot response has no Content-Length")
	}
	body := make([]byte, length)
	if _, err := io.ReadFull(f.in, body); err != nil {
		return err
	}
	return json.Unmarshal(body, v)
}

type copilotModelList struct {
	Models []struct {
		ID, Name, DefaultReasoningEffort string
		SupportedReasoningEfforts        []string
	}
}

func (p profile) copilotModels(ctx context.Context, project string) (catalogue, error) {
	r, err := startAgentRPC(ctx, p, project, true, "--server", "--stdio")
	if err != nil {
		return nil, err
	}
	defer r.close()
	var result copilotModelList
	if err := r.call("models.list", fields{}, &result); err != nil {
		return nil, err
	}
	if len(result.Models) == 0 {
		// The global SDK catalog can be empty while the current workspace
		// has a catalog. Query the session catalog without sending a turn.
		var session struct{ SessionID string }
		if err := r.call("session.create", fields{"workingDirectory": project, "mode": "empty"}, &session); err != nil {
			return nil, err
		}
		if session.SessionID == "" {
			return nil, fmt.Errorf("Copilot SDK model check returned no session")
		}
		params := fields{"sessionId": session.SessionID}
		defer r.call("session.destroy", params, nil)
		if err := r.call("session.model.list", params, &result); err != nil {
			return nil, err
		}
	}
	var list catalogue
	for _, m := range result.Models {
		if m.ID == "" || strings.HasPrefix(m.ID, "-") {
			continue
		}
		info := modelInfo{ID: m.ID, Name: m.Name, Default: m.DefaultReasoningEffort}
		for _, effort := range m.SupportedReasoningEfforts {
			if validLevel(effort) {
				info.Efforts = append(info.Efforts, effort)
			}
		}
		list = append(list, info)
	}
	return list, nil
}

// Copilot documents "auto" as a model selection. It lets the signed-in CLI
// route a turn without implying that any specific model is available.
func copilotAutoCatalog() catalogue {
	return catalogue{{ID: "auto", Name: "Copilot Auto (CLI chooses)"}}
}
