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

package syncer

import (
	"context"
	"fmt"
	"ragflow/internal/common"
	"ragflow/internal/engine/kvrocks"
	"sync"
	"time"

	"go.uber.org/zap"
)

// ConnectorLocker serializes work for one connector and knowledge base.
type ConnectorLocker interface {
	TryLock(connectorID, kbID string) (ConnectorLockLease, bool, error)
	Unlock(connectorID, kbID string)
}

const (
	// connectorLockTTL bounds how long the lock of a crashed process blocks its
	// connector. A live holder renews the lock every connectorLockRenewInterval.
	connectorLockTTL           = 60 * time.Second
	connectorLockRenewInterval = 10 * time.Second
	// connectorLockRetryDelay is the wait before a task that could not take or
	// keep the lock is tried again.
	connectorLockRetryDelay = 15 * time.Second
)

// ConnectorLockLease describes a held connector/KB lock.
type ConnectorLockLease struct {
	// Lost is closed when the lock can no longer be proven to be held. The
	// holder must then stop. A nil channel means the lock cannot be lost.
	Lost <-chan struct{}
}

func (l ConnectorLockLease) isLost() bool {
	select {
	case <-l.Lost:
		return true
	default:
		return false
	}
}

// ConnectorLock serializes connector/KB work through Redis when available.
type ConnectorLock struct {
	holder        string
	client        func() *kvrocks.Client
	ttl           time.Duration
	renewInterval time.Duration
	mu            sync.Mutex
	// held maps a locked key to the function that stops renewing it.
	held map[string]context.CancelFunc
}

// NewConnectorLock creates an empty connector/KB lock.
func NewConnectorLock() *ConnectorLock {
	return &ConnectorLock{
		holder:        common.GenerateUUID(),
		client:        kvrocks.Get,
		ttl:           connectorLockTTL,
		renewInterval: connectorLockRenewInterval,
		held:          map[string]context.CancelFunc{},
	}
}

// TryLock attempts to acquire the connector/KB lock without blocking.
func (l *ConnectorLock) TryLock(connectorID, kbID string) (ConnectorLockLease, bool, error) {
	if l == nil {
		return ConnectorLockLease{}, false, nil
	}
	key := connectorLockKey(connectorID, kbID)
	ctx, cancel := context.WithCancel(context.Background())
	l.mu.Lock()
	if _, ok := l.held[key]; ok {
		l.mu.Unlock()
		cancel()
		return ConnectorLockLease{}, false, nil
	}
	l.held[key] = cancel
	l.mu.Unlock()

	client := l.client()
	if client == nil {
		return ConnectorLockLease{}, true, nil
	}
	acquiredAt := time.Now()
	acquired, err := l.acquire(ctx, client, key)
	if err != nil || !acquired {
		l.forget(key)
		if err != nil {
			err = fmt.Errorf("acquire distributed connector lock %q: %w", key, err)
		}
		return ConnectorLockLease{}, false, err
	}
	go l.renew(ctx, cancel, client, key, acquiredAt)
	return ConnectorLockLease{Lost: ctx.Done()}, true, nil
}

func (l *ConnectorLock) acquire(ctx context.Context, client *kvrocks.Client, key string) (bool, error) {
	// Remove a lock that an earlier, failed call of this process left behind.
	if _, err := client.UpdateLease(ctx, key, l.holder, 0); err != nil {
		return false, err
	}
	return client.SetNX(ctx, key, l.holder, l.ttl)
}

// renew extends the lock until ctx ends. It cancels ctx when another holder owns
// the key, or when no renewal succeeded and the key is about to expire.
func (l *ConnectorLock) renew(ctx context.Context, cancel context.CancelFunc, client *kvrocks.Client, key string, renewedAt time.Time) {
	defer cancel()
	// Stop one interval early, so the holder is told before the key expires. The
	// timer fires even while a renewal call hangs.
	safeFor := l.ttl - l.renewInterval
	expiry := time.AfterFunc(time.Until(renewedAt.Add(safeFor)), cancel)
	defer expiry.Stop()
	ticker := time.NewTicker(l.renewInterval)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
		}
		renewedAt = time.Now()
		renewed, err := client.UpdateLease(ctx, key, l.holder, l.ttl)
		if ctx.Err() != nil {
			return
		}
		if err != nil {
			common.Warn("syncer connector lock renewal failed", zap.String("key", key), zap.Error(err))
			continue
		}
		if !renewed || !expiry.Stop() {
			common.Warn("syncer connector lock lost", zap.String("key", key))
			return
		}
		expiry.Reset(time.Until(renewedAt.Add(safeFor)))
	}
}

// Unlock releases the connector/KB lock.
func (l *ConnectorLock) Unlock(connectorID, kbID string) {
	if l == nil {
		return
	}
	key := connectorLockKey(connectorID, kbID)
	if !l.forget(key) {
		return
	}
	if client := l.client(); client != nil {
		if _, err := client.UpdateLease(context.Background(), key, l.holder, 0); err != nil {
			common.Warn("syncer connector lock release failed", zap.String("key", key), zap.Error(err))
		}
	}
}

// forget stops renewing the key and reports whether this process held it.
func (l *ConnectorLock) forget(key string) bool {
	l.mu.Lock()
	defer l.mu.Unlock()
	stop, ok := l.held[key]
	if ok {
		stop()
		delete(l.held, key)
	}
	return ok
}

func connectorLockKey(connectorID, kbID string) string {
	return fmt.Sprintf("syncer:connector-lock:%s:%s", connectorID, kbID)
}
