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

//go:build desktop && windows

package filesystem

import (
	"strings"

	"golang.org/x/sys/windows"
)

// rootIdentity returns a stable identity for the volume or file share that
// holds path. A drive letter uses its volume serial number; a UNC share uses
// the share name (lower-cased) because serial numbers are not unique across
// servers and may not be reported for a network share at all. An empty value
// means the path is not a volume or share root this platform can identify.
func rootIdentity(path string) string {
	root, isUNC := volumeRoot(path)
	if root == "" {
		return ""
	}
	if isUNC {
		// The share itself is the stable object: two servers can expose the
		// same serial, and GetVolumeInformation may fail for a share. Include
		// the queried serial when the system reports one.
		identity := "v2:" + strings.ToLower(strings.TrimSuffix(root, `\`))
		if serial, ok := volumeSerial(root); ok {
			identity += ":" + itoa(serial)
		}
		return identity
	}
	serial, ok := volumeSerial(root)
	if !ok {
		return ""
	}
	return "v1:" + itoa(serial)
}

// volumeRoot normalizes an absolute Windows path to the root that
// GetVolumeInformation accepts and reports whether it is a UNC share.
func volumeRoot(path string) (string, bool) {
	cleaned := strings.TrimSpace(path)
	if cleaned == "" {
		return "", false
	}
	// Accept the extended-length forms: \\?\C:\dir and \\?\UNC\server\share\dir.
	if strings.HasPrefix(cleaned, `\\?\UNC\`) {
		cleaned = `\\` + cleaned[len(`\\?\UNC\`):]
	} else if strings.HasPrefix(cleaned, `\\?\`) {
		cleaned = cleaned[len(`\\?\`):]
	}
	if strings.HasPrefix(cleaned, `\\`) {
		rest := strings.TrimPrefix(cleaned, `\\`)
		parts := strings.SplitN(rest, `\`, 3)
		if len(parts) < 2 || parts[0] == "" || parts[1] == "" {
			return "", false
		}
		return `\\` + parts[0] + `\` + parts[1] + `\`, true
	}
	if len(cleaned) >= 2 && cleaned[1] == ':' {
		drive := cleaned[0]
		if (drive >= 'a' && drive <= 'z') || (drive >= 'A' && drive <= 'Z') {
			return cleaned[:2] + `\`, false
		}
	}
	return "", false
}

func volumeSerial(root string) (uint32, bool) {
	rootPtr, err := windows.UTF16PtrFromString(root)
	if err != nil {
		return 0, false
	}
	var serial, maxComponent, flags uint32
	if err := windows.GetVolumeInformation(rootPtr, nil, 0, &serial, &maxComponent, &flags, nil, 0); err != nil {
		return 0, false
	}
	return serial, true
}

func itoa(value uint32) string {
	if value == 0 {
		return "0"
	}
	var digits [10]byte
	index := len(digits)
	for value > 0 {
		index--
		digits[index] = byte('0' + value%10)
		value /= 10
	}
	return string(digits[index:])
}
