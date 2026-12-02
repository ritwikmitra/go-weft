package grpc

import (
	"errors"

	"google.golang.org/genproto/googleapis/rpc/errdetails"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"

	"github.com/ritwikmitra/go-weft"
)

// ErrorDomain is the ErrorInfo domain set on errors sent by weft services.
const ErrorDomain = "weft"

// ToStatus converts err to a gRPC status error. A *weft.Error keeps its
// code, message, reason and metadata (as a google.rpc.ErrorInfo detail).
// Errors that already carry a gRPC status pass through. Anything else
// becomes INTERNAL with a generic message.
func ToStatus(err error) error {
	if err == nil {
		return nil
	}
	var we *weft.Error
	if !errors.As(err, &we) {
		if _, ok := status.FromError(err); ok {
			return err
		}
		we = weft.FromError(err)
	}
	st := status.New(codes.Code(we.Code), we.Message)
	if we.Reason != "" || len(we.Metadata) > 0 {
		if d, derr := st.WithDetails(&errdetails.ErrorInfo{Reason: we.Reason, Domain: ErrorDomain, Metadata: we.Metadata}); derr == nil {
			st = d
		}
	}
	return st.Err()
}

// FromStatus converts a gRPC error back into a *weft.Error, restoring the
// reason and metadata from an ErrorInfo detail. Use it in clients.
func FromStatus(err error) *weft.Error {
	if err == nil {
		return nil
	}
	st, ok := status.FromError(err)
	if !ok {
		return weft.FromError(err)
	}
	e := weft.NewError(weft.Code(st.Code()), "", st.Message())
	for _, d := range st.Details() {
		if info, ok := d.(*errdetails.ErrorInfo); ok {
			e.Reason, e.Metadata = info.GetReason(), info.GetMetadata()
		}
	}
	return e
}
