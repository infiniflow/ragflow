//
//  Copyright 2026 The InfiniFlow Authors. All Rights Reserved.
//
//  Licensed under the Apache License, Version 2.0 (the "License");
//  you may not use this file except in compliance with the License.
//  You may obtain a copy of the License at
//
//      http://www.apache.org/licenses/LICENSE-2.0
//
//  Unless required by applicable law or agreed to in writing, software
//  distributed under the License is distributed on an "AS IS" BASIS,
//  WITHOUT WARRANTIES OR CONDITIONS OF ANY KIND, either express or implied.
//  See the License for the specific language governing permissions and
//  limitations under the License.
//

package connector

import (
	"bytes"
	"errors"
	"io"
	"math"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

const (
	oversizedBodyChunks = 16384 // 64 MiB in 4 KiB chunks
	oversizedBodyChunk  = 4096
)

// newOversizedBodyServer serves a 64 MiB body. wasCutShort waits for the
// handler to finish and reports whether the client hung up before the whole
// body was written. A client that buffers the body first writes all of it; one
// that stops at a small threshold leaves the server blocked on a full socket,
// which ends when the client closes the connection. Socket buffers hold a few
// MiB at most, so half the body is a safe boundary.
func newOversizedBodyServer(t *testing.T) (server *httptest.Server, wasCutShort func() bool) {
	t.Helper()
	var written atomic.Int64
	done := make(chan struct{})
	server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		defer close(done)
		chunk := bytes.Repeat([]byte("x"), oversizedBodyChunk)
		for i := 0; i < oversizedBodyChunks; i++ {
			n, err := w.Write(chunk)
			written.Add(int64(n))
			if err != nil {
				return
			}
		}
	}))
	t.Cleanup(server.Close)
	return server, func() bool {
		t.Helper()
		select {
		case <-done:
		case <-time.After(10 * time.Second):
			t.Fatal("server handler still writing 10s after the client finished")
		}
		return written.Load() < oversizedBodyChunks*oversizedBodyChunk/2
	}
}

// countingReader serves an endless stream of 'x' and records how much was read.
type countingReader struct{ read int64 }

func (r *countingReader) Read(p []byte) (int, error) {
	for i := range p {
		p[i] = 'x'
	}
	r.read += int64(len(p))
	return len(p), nil
}

func TestReadCappedBody(t *testing.T) {
	t.Run("body at the limit is returned", func(t *testing.T) {
		got, err := readCappedBody(strings.NewReader("12345"), 5)
		if err != nil || string(got) != "12345" {
			t.Fatalf("readCappedBody = %q, %v, want the body", got, err)
		}
	})
	t.Run("body one byte over the limit is an over-cap error", func(t *testing.T) {
		if _, err := readCappedBody(strings.NewReader("123456"), 5); !errors.Is(err, errDownloadOverCap) {
			t.Fatalf("readCappedBody error = %v, want errDownloadOverCap", err)
		}
	})
	t.Run("an endless body is not read to the end", func(t *testing.T) {
		source := &countingReader{}
		if _, err := readCappedBody(source, 1024); !errors.Is(err, errDownloadOverCap) {
			t.Fatalf("readCappedBody error = %v, want errDownloadOverCap", err)
		}
		// io.LimitReader shortens every read to what is left of limit+1.
		if source.read > 1024+1 {
			t.Fatalf("read %d bytes from the source, want at most %d", source.read, 1024+1)
		}
	})
	t.Run("the largest limit does not wrap and reads the whole body", func(t *testing.T) {
		got, err := readCappedBody(strings.NewReader("hello"), math.MaxInt64)
		if err != nil || string(got) != "hello" {
			t.Fatalf("readCappedBody = %q, %v, want the body", got, err)
		}
	})
	t.Run("a read error is returned as is", func(t *testing.T) {
		boom := errors.New("boom")
		if _, err := readCappedBody(io.MultiReader(bytes.NewReader([]byte("ab")), errReader{boom}), 100); !errors.Is(err, boom) {
			t.Fatalf("readCappedBody error = %v, want the read error", err)
		}
	})
}

type errReader struct{ err error }

func (r errReader) Read([]byte) (int, error) { return 0, r.err }

func TestDownloadOverCapAsIneligible(t *testing.T) {
	over := downloadOverCapAsIneligible(errDownloadOverCap, "big.pdf")
	if !errors.Is(over, ErrDocumentIneligible) || !strings.Contains(over.Error(), "big.pdf") {
		t.Fatalf("over-cap error = %v, want ErrDocumentIneligible naming the file", over)
	}
	other := errors.New("network down")
	if got := downloadOverCapAsIneligible(other, "a.txt"); got != other {
		t.Fatalf("other error = %v, want it unchanged", got)
	}
	if got := downloadOverCapAsIneligible(nil, "a.txt"); got != nil {
		t.Fatalf("nil error = %v, want nil", got)
	}
}

func TestEffectiveSizeThreshold(t *testing.T) {
	for name, tc := range map[string]struct{ value, want int64 }{
		"positive value is kept": {4096, 4096},
		"zero uses the fallback": {0, 20},
		"negative uses fallback": {-1, 20},
	} {
		t.Run(name, func(t *testing.T) {
			if got := effectiveSizeThreshold(tc.value, 20); got != tc.want {
				t.Fatalf("effectiveSizeThreshold(%d, 20) = %d, want %d", tc.value, got, tc.want)
			}
		})
	}
}
