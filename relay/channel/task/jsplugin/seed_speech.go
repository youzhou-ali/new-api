package jsplugin

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"os"
	"strings"

	"github.com/QuantumNous/new-api/common"
)

// At 48 kHz, 16-bit mono PCM needs 128,000 base64 bytes per second.
// 1 GiB covers more than two hours of speech. Bound individual JSONL
// records and the events passed to JS independently of the audio.
const maxSeedSpeechBytes = 1 << 30

func readSeedSpeech(ctx context.Context, src io.Reader) (any, *os.File, error) {
	reader := bufio.NewReaderSize(src, 256<<10)
	prefix, err := reader.Peek(reader.Size())
	if errors.Is(err, io.EOF) {
		return string(prefix), nil, nil
	}
	if err != nil {
		return nil, nil, err
	}

	audio, err := os.CreateTemp("", "relay-speech-*")
	if err != nil {
		return nil, nil, err
	}
	// Unlink the private file immediately. Closing the descriptor (including
	// on process exit) releases the data without leaving a retrievable path.
	keep := false
	defer func() {
		if !keep {
			_ = audio.Close()
		}
	}()
	if err := os.Remove(audio.Name()); err != nil {
		return nil, nil, err
	}
	out := bufio.NewWriterSize(audio, 64<<10)
	_, _ = out.WriteString(`{"audio_chunks":[`)
	input := &io.LimitedReader{R: reader, N: maxSeedSpeechBytes + 1}
	lines := bufio.NewScanner(input)
	lines.Buffer(make([]byte, 64<<10), 16<<20)
	var events strings.Builder
	count := 0
	for lines.Scan() {
		if err := ctx.Err(); err != nil {
			return nil, nil, err
		}
		line := bytes.TrimSpace(lines.Bytes())
		if len(line) == 0 {
			continue
		}
		var event struct {
			Event string          `json:"event"`
			Audio json.RawMessage `json:"audio"`
		}
		if err := common.Unmarshal(line, &event); err != nil {
			return nil, nil, errors.New("invalid speech event")
		}
		if event.Event == "audio" {
			// Retain the JSON string verbatim, including any escaped slashes.
			if len(event.Audio) <= 2 || event.Audio[0] != '"' {
				return nil, nil, errors.New("invalid speech chunk")
			}
			if count > 0 {
				_ = out.WriteByte(',')
			}
			if _, err := out.Write(event.Audio); err != nil {
				return nil, nil, err
			}
			count++
			continue
		}
		if events.Len()+len(line)+1 > maxTaskPluginInlineResultBytes {
			return nil, nil, errors.New("speech metadata exceeds size limit")
		}
		events.Write(line)
		events.WriteByte('\n')
		if event.Event == "final" {
			break
		}
	}
	if err := lines.Err(); err != nil {
		return nil, nil, err
	}
	if input.N <= 0 || count == 0 {
		return nil, nil, errors.New("speech audio missing or exceeds size limit")
	}
	if err := out.Flush(); err != nil {
		return nil, nil, err
	}
	keep = true
	return map[string]any{"events": events.String(), "audioChunkCount": count}, audio, nil
}

// metadata is the plugin's JSON object with the audio array omitted.
func finishSeedSpeech(audio *os.File, metadata []byte) error {
	if len(metadata) < 3 || metadata[0] != '{' {
		return errors.New("invalid speech metadata")
	}
	if _, err := audio.WriteString("],"); err != nil {
		return err
	}
	if _, err := audio.Write(metadata[1:]); err != nil {
		return err
	}
	_, err := audio.Seek(0, io.SeekStart)
	return err
}
