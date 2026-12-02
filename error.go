package weft

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strconv"
)

// Code is a canonical error code. The values match google.rpc.Code, so they
// map one-to-one onto gRPC status codes.
type Code uint32

// Canonical error codes.
const (
	CodeOK                 Code = 0
	CodeCanceled           Code = 1
	CodeUnknown            Code = 2
	CodeInvalidArgument    Code = 3
	CodeDeadlineExceeded   Code = 4
	CodeNotFound           Code = 5
	CodeAlreadyExists      Code = 6
	CodePermissionDenied   Code = 7
	CodeResourceExhausted  Code = 8
	CodeFailedPrecondition Code = 9
	CodeAborted            Code = 10
	CodeOutOfRange         Code = 11
	CodeUnimplemented      Code = 12
	CodeInternal           Code = 13
	CodeUnavailable        Code = 14
	CodeDataLoss           Code = 15
	CodeUnauthenticated    Code = 16
)

var codeNames = [...]string{
	"OK", "CANCELLED", "UNKNOWN", "INVALID_ARGUMENT", "DEADLINE_EXCEEDED", "NOT_FOUND",
	"ALREADY_EXISTS", "PERMISSION_DENIED", "RESOURCE_EXHAUSTED", "FAILED_PRECONDITION",
	"ABORTED", "OUT_OF_RANGE", "UNIMPLEMENTED", "INTERNAL", "UNAVAILABLE", "DATA_LOSS",
	"UNAUTHENTICATED",
}

var codeHTTP = [...]int{
	http.StatusOK, 499, http.StatusInternalServerError, http.StatusBadRequest,
	http.StatusGatewayTimeout, http.StatusNotFound, http.StatusConflict, http.StatusForbidden,
	http.StatusTooManyRequests, http.StatusBadRequest, http.StatusConflict, http.StatusBadRequest,
	http.StatusNotImplemented, http.StatusInternalServerError, http.StatusServiceUnavailable,
	http.StatusInternalServerError, http.StatusUnauthorized,
}

// String returns the canonical name, for example "NOT_FOUND".
func (c Code) String() string {
	if int(c) < len(codeNames) {
		return codeNames[c]
	}
	return "CODE(" + strconv.FormatUint(uint64(c), 10) + ")"
}

// HTTPStatus returns the HTTP status for the code, following the
// google.rpc.Code mapping.
func (c Code) HTTPStatus() int {
	if int(c) < len(codeHTTP) {
		return codeHTTP[c]
	}
	return http.StatusInternalServerError
}

// ServerFault reports whether the code means the server failed, as opposed
// to the caller sending a bad or unauthorised request: UNKNOWN,
// DEADLINE_EXCEEDED, UNIMPLEMENTED, INTERNAL, UNAVAILABLE and DATA_LOSS.
// These are the codes the OpenTelemetry semantic conventions treat as
// server errors; weft logs them at error level and marks their spans failed.
func (c Code) ServerFault() bool {
	switch c {
	case CodeUnknown, CodeDeadlineExceeded, CodeUnimplemented, CodeInternal, CodeUnavailable, CodeDataLoss:
		return true
	}
	return false
}

// Error is the single error model for every transport. It is sent as JSON
// over HTTP and as a google.rpc.Status with an ErrorInfo detail over gRPC.
//
// Reason is a stable, machine-readable identifier such as "ORDER_NOT_FOUND";
// clients and agents should branch on Code and Reason, never on Message.
type Error struct {
	Code     Code              `json:"-"`
	Reason   string            `json:"reason,omitempty"`
	Message  string            `json:"message"`
	Metadata map[string]string `json:"metadata,omitempty"`
	cause    error
}

// NewError creates an Error.
func NewError(code Code, reason, message string) *Error {
	return &Error{Code: code, Reason: reason, Message: message}
}

// Errorf creates an Error with a formatted message.
func Errorf(code Code, reason, format string, args ...any) *Error {
	return &Error{Code: code, Reason: reason, Message: fmt.Sprintf(format, args...)}
}

// Wrap creates an Error that keeps err as its cause. The cause is logged but
// never sent to clients.
func Wrap(err error, code Code, reason, message string) *Error {
	return &Error{Code: code, Reason: reason, Message: message, cause: err}
}

// WithMetadata returns a copy of e with the key/value pairs added.
func (e *Error) WithMetadata(kv ...string) *Error {
	c := *e
	c.Metadata = make(map[string]string, len(e.Metadata)+len(kv)/2)
	for k, v := range e.Metadata {
		c.Metadata[k] = v
	}
	for i := 0; i+1 < len(kv); i += 2 {
		c.Metadata[kv[i]] = kv[i+1]
	}
	return &c
}

func (e *Error) Error() string {
	s := e.Code.String()
	if e.Reason != "" {
		s += " " + e.Reason
	}
	s += ": " + e.Message
	if e.cause != nil {
		s += ": " + e.cause.Error()
	}
	return s
}

// Unwrap returns the cause.
func (e *Error) Unwrap() error { return e.cause }

// Is reports whether target is an *Error with the same Code and Reason, so
// errors.Is(err, ErrNotFound) works with sentinel values.
func (e *Error) Is(target error) bool {
	t, ok := target.(*Error)
	return ok && t.Code == e.Code && t.Reason == e.Reason
}

// HTTPStatus returns the HTTP status for the error.
func (e *Error) HTTPStatus() int { return e.Code.HTTPStatus() }

// MarshalJSON writes {"code":"NOT_FOUND","reason":...,"message":...,"metadata":...}.
func (e *Error) MarshalJSON() ([]byte, error) {
	type alias Error
	return json.Marshal(struct {
		Code string `json:"code"`
		*alias
	}{e.Code.String(), (*alias)(e)})
}

// UnmarshalJSON reads the format written by MarshalJSON.
func (e *Error) UnmarshalJSON(b []byte) error {
	type alias Error
	aux := struct {
		Code string `json:"code"`
		*alias
	}{alias: (*alias)(e)}
	if err := json.Unmarshal(b, &aux); err != nil {
		return err
	}
	e.Code = CodeUnknown
	for i, n := range codeNames {
		if n == aux.Code {
			e.Code = Code(i)
		}
	}
	return nil
}

// FromError converts any error to an *Error. Context errors map to
// CANCELLED and DEADLINE_EXCEEDED. Any other error becomes INTERNAL with a
// generic message, so internal details never leak to clients; the original
// error is kept as the cause for logging.
func FromError(err error) *Error {
	if err == nil {
		return nil
	}
	var e *Error
	if errors.As(err, &e) {
		return e
	}
	switch {
	case errors.Is(err, context.DeadlineExceeded):
		return Wrap(err, CodeDeadlineExceeded, "", "deadline exceeded")
	case errors.Is(err, context.Canceled):
		return Wrap(err, CodeCanceled, "", "request cancelled")
	}
	return Wrap(err, CodeInternal, "", "internal error")
}

// CodeOf returns the code of err, CodeOK for nil.
func CodeOf(err error) Code {
	if err == nil {
		return CodeOK
	}
	return FromError(err).Code
}
