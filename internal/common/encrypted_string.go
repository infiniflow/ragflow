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

package common

import (
	"crypto/rand"
	"database/sql"
	"database/sql/driver"
	"encoding/base64"
	"errors"
	"fmt"
	"strings"
)

// EncryptedString stores a secret encrypted at rest when
// EnvRAGFlowConnectorKey is set, and as plain text otherwise. Values
// written before encryption was enabled are read back unchanged.
type EncryptedString string

var (
	errEncryptedStringKeyNotSet = errors.New("encrypted value stored but " + EnvRAGFlowConnectorKey + " is not set")
	errEncryptedStringDecrypt   = errors.New("cannot decrypt value: wrong " + EnvRAGFlowConnectorKey + " or corrupted value")
)

var (
	_ driver.Valuer = EncryptedString("")
	_ sql.Scanner   = (*EncryptedString)(nil)
)

func (e EncryptedString) Value() (driver.Value, error) {
	if e == "" {
		return "", nil
	}
	if strings.HasPrefix(string(e), connectorCredentialsPrefix) {
		return string(e), nil
	}
	key, err := ConnectorKey()
	if err != nil {
		return nil, err
	}
	if key == nil {
		return string(e), nil
	}
	gcm, err := connectorCredentialsCipher(key)
	if err != nil {
		return nil, err
	}
	nonce := make([]byte, gcm.NonceSize())
	if _, err := rand.Read(nonce); err != nil {
		return nil, fmt.Errorf("cannot generate nonce: %w", err)
	}
	sealed := gcm.Seal(nonce, nonce, []byte(e), nil)
	return connectorCredentialsPrefix + base64.StdEncoding.EncodeToString(sealed), nil
}

func (e *EncryptedString) Scan(src any) error {
	if src == nil {
		*e = ""
		return nil
	}
	var s string
	switch v := src.(type) {
	case string:
		s = v
	case []byte:
		s = string(v)
	default:
		return fmt.Errorf("cannot scan %T into EncryptedString", src)
	}
	if !strings.HasPrefix(s, connectorCredentialsPrefix) {
		*e = EncryptedString(s)
		return nil
	}
	key, err := ConnectorKey()
	if err != nil {
		return err
	}
	if key == nil {
		return errEncryptedStringKeyNotSet
	}
	gcm, err := connectorCredentialsCipher(key)
	if err != nil {
		return err
	}
	sealed, err := base64.StdEncoding.DecodeString(strings.TrimPrefix(s, connectorCredentialsPrefix))
	if err != nil || len(sealed) < gcm.NonceSize() {
		return errEncryptedStringDecrypt
	}
	plain, err := gcm.Open(nil, sealed[:gcm.NonceSize()], sealed[gcm.NonceSize():], nil)
	if err != nil {
		return errEncryptedStringDecrypt
	}
	*e = EncryptedString(plain)
	return nil
}
