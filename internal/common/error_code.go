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

import "errors"

type ErrorCode int

const (
	CodeSuccess                 ErrorCode = 0
	CodeLackResources           ErrorCode = 1
	CodeNotEffective            ErrorCode = 10
	CodeExceptionError          ErrorCode = 100
	CodeArgumentError           ErrorCode = 101
	CodeDataError               ErrorCode = 102
	CodeOperatingError          ErrorCode = 103
	CodeTimeoutError            ErrorCode = 104
	CodeConnectionError         ErrorCode = 105
	CodeRunning                 ErrorCode = 106
	CodeResourceExhausted       ErrorCode = 107
	CodePermissionError         ErrorCode = 108
	CodeAuthenticationError     ErrorCode = 109
	CodeParamError              ErrorCode = 110
	CodeConnectionPoolExhausted ErrorCode = 111
	CodeLicenseValid            ErrorCode = 320
	CodeLicenseInactiveError    ErrorCode = 321
	CodeLicenseExpiredError     ErrorCode = 322
	CodeLicenseDigestError      ErrorCode = 323
	CodeLicenseTimeRollback     ErrorCode = 324
	CodeLicenseNotFound         ErrorCode = 325
	CodeLicenseUnexpectedError  ErrorCode = 326
	CodeLicenseNotValidYet      ErrorCode = 327
	CodeErrorServerStatus       ErrorCode = 330
	CodeBadRequest              ErrorCode = 400
	CodeUnauthorized            ErrorCode = 401
	CodeForbidden               ErrorCode = 403
	CodeNotFound                ErrorCode = 404
	CodeConflict                ErrorCode = 409
	CodeServerError             ErrorCode = 500
	CodeNotImplemented          ErrorCode = 501
	CodeWarning                 ErrorCode = 999

	// Billing error codes match the Python RetCode values the web client
	// already handles in showPriceModal.
	CodeBillingResourceInsufficient ErrorCode = 2000
	CodeBillingAppsInsufficient     ErrorCode = 2001
	CodeBillingSeatsInsufficient    ErrorCode = 2002
	CodeBillingStorageInsufficient  ErrorCode = 2003
	CodeBillingPointsInsufficient   ErrorCode = 2004
	CodeBillingSubscriptionInvalid  ErrorCode = 2005
	CodeBillingPaymentFailed        ErrorCode = 2006
)

var errorMessages = map[ErrorCode]string{
	CodeSuccess:                     "Success",
	CodeLackResources:               "Lack resources",
	CodeNotEffective:                "Not effective",
	CodeExceptionError:              "System exception",
	CodeArgumentError:               "Invalid argument",
	CodeDataError:                   "Data error",
	CodeOperatingError:              "Operation error",
	CodeTimeoutError:                "Timeout",
	CodeConnectionError:             "Connection error",
	CodeRunning:                     "System running",
	CodeResourceExhausted:           "Resource exhausted",
	CodePermissionError:             "Permission denied",
	CodeAuthenticationError:         "Authentication failed",
	CodeParamError:                  "Invalid parameters",
	CodeConnectionPoolExhausted:     "Connection pool exhausted",
	CodeLicenseValid:                "License valid",
	CodeLicenseInactiveError:        "License inactive",
	CodeLicenseExpiredError:         "License expired",
	CodeLicenseDigestError:          "License digest error",
	CodeLicenseTimeRollback:         "License time rollback detected",
	CodeLicenseNotFound:             "License not found",
	CodeLicenseUnexpectedError:      "Unexpected license error",
	CodeLicenseNotValidYet:          "License not valid yet",
	CodeErrorServerStatus:           "Error server status",
	CodeBadRequest:                  "Bad request",
	CodeUnauthorized:                "Unauthorized",
	CodeForbidden:                   "Forbidden",
	CodeNotFound:                    "Resource not found",
	CodeConflict:                    "Resource conflict",
	CodeServerError:                 "Internal server error",
	CodeNotImplemented:              "Not implemented",
	CodeBillingResourceInsufficient: "Billing resource insufficient",
	CodeBillingAppsInsufficient:     "Billing apps insufficient",
	CodeBillingSeatsInsufficient:    "Billing seats insufficient",
	CodeBillingStorageInsufficient:  "Billing storage insufficient",
	CodeBillingPointsInsufficient:   "Billing points insufficient",
	CodeBillingSubscriptionInvalid:  "Billing subscription invalid",
	CodeBillingPaymentFailed:        "Billing payment failed",
}

func (e ErrorCode) Message() string {
	if msg, ok := errorMessages[e]; ok {
		return msg
	}
	return "Unknown error"
}

// CodedError pairs a business ErrorCode with a message so handlers can return
// the established {code, message} contract (HTTP 200) instead of a generic
// HTTP 500 for expected domain failures.
type CodedError struct {
	Code    ErrorCode
	Message string
}

func (e *CodedError) Error() string { return e.Message }

func NewCodedError(code ErrorCode, message string) *CodedError {
	return &CodedError{Code: code, Message: message}
}

var (
	ErrInvalidToken = errors.New("invalid token")
	ErrNotAdmin     = errors.New("user is not admin")
	ErrUserInactive = errors.New("user is inactive")
	ErrUserNotFound = errors.New("user not found")
	// ErrNotFound is returned when an object is not found
	ErrNotFound = errors.New("object not found")
	// ErrBucketNotFound is returned when a bucket is not found
	ErrBucketNotFound = errors.New("bucket not found")
	ErrTaskNotFound   = errors.New("task id not found")
	// ErrTaskCanceledByUser is the cancellation cause set when a user stops a
	// running task. Other cancellation causes (shutdown, lease loss) leave it
	// unset so metering can tell an intentional stop from an interruption.
	ErrTaskCanceledByUser = errors.New("task canceled by user")
)
