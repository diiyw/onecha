package chat

import (
	"bufio"
	"io"
	"strings"
)

// sseReader reads `data:` payloads from a text/event-stream response.
type sseReader struct {
	reader *bufio.Reader
}

func newSSEReader(source io.Reader) *sseReader {
	return &sseReader{reader: bufio.NewReaderSize(source, 32*1024)}
}

// next returns the next non-empty data payload, or ok=false at end of stream.
func (r *sseReader) next() (data string, ok bool, err error) {
	for {
		line, readErr := r.reader.ReadString('\n')
		if readErr != nil && line == "" {
			if readErr == io.EOF {
				return "", false, nil
			}
			return "", false, readErr
		}
		line = strings.TrimRight(line, "\r\n")
		if line == "" {
			continue
		}
		if !strings.HasPrefix(line, "data:") {
			continue
		}
		if data := strings.TrimSpace(strings.TrimPrefix(line, "data:")); data != "" {
			return data, true, nil
		}
	}
}
