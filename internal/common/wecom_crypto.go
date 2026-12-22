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

package common

import (
	"crypto/aes"
	"crypto/cipher"
	"crypto/sha1"
	"crypto/subtle"
	"encoding/base64"
	"encoding/binary"
	"encoding/hex"
	"errors"
	"fmt"
	"sort"
	"strings"
)

const weComPKCS7BlockSize = 32

// WeComCallbackCrypto verifies and decrypts WeCom callback payloads.
type WeComCallbackCrypto struct {
	token     string
	aesKey    []byte
	receiveID string
}

// NewWeComCallbackCrypto builds a callback verifier from WeCom settings.
func NewWeComCallbackCrypto(token, encodingAESKey, receiveID string) (*WeComCallbackCrypto, error) {
	if strings.TrimSpace(token) == "" {
		return nil, errors.New("WeCom callback token is required")
	}
	if len(encodingAESKey) != 43 {
		return nil, fmt.Errorf("WeCom EncodingAESKey must be 43 characters, got %d", len(encodingAESKey))
	}
	aesKey, err := base64.StdEncoding.DecodeString(encodingAESKey + "=")
	if err != nil {
		return nil, fmt.Errorf("decode WeCom EncodingAESKey: %w", err)
	}
	if len(aesKey) != 32 {
		return nil, fmt.Errorf("decoded WeCom AES key must be 32 bytes, got %d", len(aesKey))
	}
	return &WeComCallbackCrypto{token: token, aesKey: aesKey, receiveID: receiveID}, nil
}

// Decrypt validates the callback signature and decrypts an encrypted payload.
func (c *WeComCallbackCrypto) Decrypt(signature, timestamp, nonce, encrypted string) ([]byte, error) {
	if c == nil || signature == "" || timestamp == "" || nonce == "" || encrypted == "" {
		return nil, errors.New("missing WeCom signature parameters")
	}
	parts := []string{c.token, timestamp, nonce, encrypted}
	sort.Strings(parts)
	hash := sha1.Sum([]byte(strings.Join(parts, "")))
	expected := hex.EncodeToString(hash[:])
	if subtle.ConstantTimeCompare([]byte(strings.ToLower(signature)), []byte(expected)) != 1 {
		return nil, errors.New("invalid WeCom message signature")
	}
	ciphertext, err := base64.StdEncoding.DecodeString(encrypted)
	if err != nil {
		return nil, fmt.Errorf("decode WeCom ciphertext: %w", err)
	}
	block, err := aes.NewCipher(c.aesKey)
	if err != nil {
		return nil, err
	}
	if len(ciphertext) == 0 || len(ciphertext)%block.BlockSize() != 0 {
		return nil, errors.New("invalid WeCom ciphertext length")
	}
	plaintext := make([]byte, len(ciphertext))
	cipher.NewCBCDecrypter(block, c.aesKey[:block.BlockSize()]).CryptBlocks(plaintext, ciphertext)
	plaintext, err = removeWeComPKCS7Padding(plaintext)
	if err != nil {
		return nil, err
	}
	if len(plaintext) < 20 {
		return nil, errors.New("invalid WeCom decrypted payload")
	}
	messageLength := int(binary.BigEndian.Uint32(plaintext[16:20]))
	messageEnd := 20 + messageLength
	if messageLength < 0 || messageEnd > len(plaintext) {
		return nil, errors.New("invalid WeCom decrypted message length")
	}
	if receiveID := string(plaintext[messageEnd:]); c.receiveID != "" && receiveID != c.receiveID {
		return nil, fmt.Errorf("WeCom receive ID mismatch: got %q", receiveID)
	}
	return plaintext[20:messageEnd], nil
}

func removeWeComPKCS7Padding(payload []byte) ([]byte, error) {
	if len(payload) == 0 {
		return nil, errors.New("empty WeCom padded payload")
	}
	padding := int(payload[len(payload)-1])
	if padding < 1 || padding > weComPKCS7BlockSize || padding > len(payload) {
		return nil, errors.New("invalid WeCom PKCS#7 padding")
	}
	for _, value := range payload[len(payload)-padding:] {
		if int(value) != padding {
			return nil, errors.New("invalid WeCom PKCS#7 padding bytes")
		}
	}
	return payload[:len(payload)-padding], nil
}
