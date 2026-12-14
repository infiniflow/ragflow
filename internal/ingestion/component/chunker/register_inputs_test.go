// Copyright 2026 The InfiniFlow Authors. All Rights Reserved.
//
// Licensed under the Apache License, Version 2.0 (the "License");
// you may not use this file except in compliance with the License.
// You may obtain a copy of the License at
//
//     http://www.apache.org/licenses/LICENSE-2.0

package chunker

import "testing"

// TestChunkerInputsAdvertiseOnlySupportedFields pins the registered descriptor
// to the fields the chunkers read. #23137 removed the text/markdown/html wire
// fields and their decoder handling, but left a `text` entry describing an
// input that no chunker consumes and no OSS component produces.
func TestChunkerInputsAdvertiseOnlySupportedFields(t *testing.T) {
	if _, ok := ChunkerInputs["text"]; ok {
		t.Fatal("ChunkerInputs advertises `text`, which the chunker decoder no longer reads")
	}
	for _, key := range []string{"chunks", "name", "file_type", "_created_time", "_elapsed_time"} {
		if _, ok := ChunkerInputs[key]; !ok {
			t.Fatalf("ChunkerInputs is missing the supported field %q", key)
		}
	}
}
