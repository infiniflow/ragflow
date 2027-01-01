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

package handler

import (
	"io"

	"ragflow/internal/common"

	"github.com/gin-gonic/gin"
	"github.com/gin-gonic/gin/binding"
)

// bindJSONWithNumber decodes a JSON request body with Decoder.UseNumber so
// metadata numbers (external IDs, 19-digit keys) keep their exact value
// instead of passing through float64 on the way to the service layer.
func bindJSONWithNumber(c *gin.Context, dst any) error {
	body, err := io.ReadAll(c.Request.Body)
	if err != nil {
		return err
	}
	if err := common.UnmarshalJSONWithNumber(body, dst); err != nil {
		return err
	}
	if binding.Validator != nil {
		return binding.Validator.ValidateStruct(dst)
	}
	return nil
}
