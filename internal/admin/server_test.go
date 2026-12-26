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

package admin

import (
	"io"
	"net"
	"net/http"
	"testing"
	"testing/synctest"
	"time"
)

// pipeListener accepts in-memory connections, whose deadlines follow the synctest clock.
type pipeListener struct{ conns chan net.Conn }

func (l pipeListener) Accept() (net.Conn, error) {
	conn, ok := <-l.conns
	if !ok {
		return nil, net.ErrClosed
	}
	return conn, nil
}

func (l pipeListener) Close() error {
	close(l.conns)
	return nil
}

func (l pipeListener) Addr() net.Addr { return &net.TCPAddr{} }

func TestHTTPServerClosesSilentConnections(t *testing.T) {
	// The half second that net/http lingers below would hide a slightly shorter ReadTimeout.
	if got := newHTTPServer("", nil).ReadTimeout; got != 60*time.Second {
		t.Errorf("ReadTimeout = %s, want 1m0s", got)
	}
	for name, tc := range map[string]struct {
		sent  string
		limit time.Duration
	}{
		"unfinished request header": {"GET / HTTP/1.1\r\nHost: admin\r\n", 10 * time.Second},
		"unfinished request body":   {"POST / HTTP/1.1\r\nHost: admin\r\nContent-Length: 2\r\n\r\n{", 60 * time.Second},
		"idle after a request":      {"GET / HTTP/1.1\r\nHost: admin\r\n\r\n", 120 * time.Second},
	} {
		t.Run(name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				client, conn := net.Pipe()
				listener := pipeListener{conns: make(chan net.Conn, 1)}
				listener.conns <- conn
				srv := newHTTPServer("", http.NotFoundHandler())
				go srv.Serve(listener)
				// net/http lingers for half a second on a connection with an unread body.
				defer time.Sleep(time.Second)
				defer srv.Close()

				start := time.Now()
				if _, err := io.WriteString(client, tc.sent); err != nil {
					t.Fatal(err)
				}
				if err := client.SetReadDeadline(start.Add(tc.limit + time.Second)); err != nil {
					t.Fatal(err)
				}
				if _, err := io.Copy(io.Discard, client); err != nil {
					t.Errorf("the connection is still open after %s: %v", tc.limit, err)
				}
				// Without IdleTimeout, net/http would use the shorter ReadTimeout.
				if open := time.Since(start); open < tc.limit {
					t.Errorf("the connection was closed after %s, want %s", open, tc.limit)
				}
			})
		})
	}
}
