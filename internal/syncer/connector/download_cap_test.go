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
	"strings"
	"testing"
)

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
		// io.ReadAll over a LimitReader asks for at most limit+1 bytes in total,
		// plus at most one buffer's worth of read-ahead.
		if source.read > 1024+1+512 {
			t.Fatalf("read %d bytes from the source, want at most about the limit", source.read)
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
