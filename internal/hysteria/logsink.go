package hysteria

import (
	"bytes"
	"io"
	"strings"
	"sync"
)

const (
	tailLines   = 20
	maxLineSize = 64 << 10
	logPrefix   = "[hysteria2] "
)

// lineSink splits process output into lines, remembers the most recent ones
// for error messages and forwards each line to an optional writer.
type lineSink struct {
	mu   sync.Mutex
	buf  []byte
	tail []string
	out  io.Writer
}

func (s *lineSink) Write(p []byte) (int, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	s.buf = append(s.buf, p...)
	for {
		i := bytes.IndexByte(s.buf, '\n')
		if i < 0 {
			break
		}
		s.addLine(string(s.buf[:i]))
		s.buf = s.buf[i+1:]
	}
	if len(s.buf) > maxLineSize {
		s.addLine(string(s.buf))
		s.buf = nil
	}
	return len(p), nil
}

// flush emits a trailing line that had no newline.
func (s *lineSink) flush() {
	s.mu.Lock()
	defer s.mu.Unlock()

	if len(s.buf) > 0 {
		s.addLine(string(s.buf))
		s.buf = nil
	}
}

// addLine must be called with s.mu held.
func (s *lineSink) addLine(line string) {
	line = strings.TrimRight(line, "\r")
	if line == "" {
		return
	}
	s.tail = append(s.tail, line)
	if len(s.tail) > tailLines {
		s.tail = s.tail[len(s.tail)-tailLines:]
	}
	if s.out != nil {
		_, _ = io.WriteString(s.out, logPrefix+line+"\n")
	}
}

// last returns the final n lines joined with " | ".
func (s *lineSink) last(n int) string {
	s.mu.Lock()
	defer s.mu.Unlock()

	t := s.tail
	if len(t) > n {
		t = t[len(t)-n:]
	}
	return strings.Join(t, " | ")
}
