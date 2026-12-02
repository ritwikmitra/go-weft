package protohttp

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"mime"
	"net/http"
	"strconv"
	"strings"

	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/reflect/protoreflect"

	"github.com/ritwikmitra/go-weft"
)

// decodeBody reads r's JSON body into msg: the whole message when body is
// "*", else the top-level field named body. An empty body leaves msg
// unchanged. A non-JSON content type is UNSUPPORTED_MEDIA_TYPE and
// malformed JSON is BAD_REQUEST (both WEFT1201).
func decodeBody(r *http.Request, msg proto.Message, body string) error {
	if ct := r.Header.Get("Content-Type"); ct != "" {
		if mt, _, _ := mime.ParseMediaType(ct); mt != "application/json" {
			return weft.Errorf(weft.CodeInvalidArgument, "UNSUPPORTED_MEDIA_TYPE",
				"content type %q is not supported; send application/json (WEFT1201)", mt)
		}
	}
	data, err := io.ReadAll(r.Body)
	if err != nil {
		return err // MaxBytesError is mapped by the transport
	}
	if len(bytes.TrimSpace(data)) == 0 {
		return nil
	}
	if body == "*" {
		if err := UnmarshalOptions.Unmarshal(data, msg); err != nil {
			return invalid("body: %v", err)
		}
		return nil
	}
	return mergeField(msg, body, data)
}

// mergeField decodes data as the value of msg's top-level field and merges
// it into msg. The data is wrapped as {"field": <data>} so scalars, lists
// and messages all decode with protojson rules.
func mergeField(msg proto.Message, field string, data []byte) error {
	fd := msg.ProtoReflect().Descriptor().Fields().ByName(protoreflect.Name(field))
	if fd == nil {
		return fmt.Errorf("protohttp: body field %q not found", field)
	}
	wrapped := make([]byte, 0, len(data)+len(fd.JSONName())+6)
	wrapped = append(wrapped, '{')
	wrapped = strconv.AppendQuote(wrapped, fd.JSONName())
	wrapped = append(wrapped, ':')
	wrapped = append(wrapped, data...)
	wrapped = append(wrapped, '}')
	tmp := msg.ProtoReflect().New().Interface()
	if err := UnmarshalOptions.Unmarshal(wrapped, tmp); err != nil {
		return invalid("body: %v", err)
	}
	proto.Merge(msg, tmp)
	return nil
}

var errUnknownField = errors.New("unknown field")

// setPath sets the field at a dotted path (proto or JSON names) from string
// values, creating intermediate messages. It returns errUnknownField when a
// name matches no field.
func setPath(m protoreflect.Message, path string, values []string) error {
	parts := strings.Split(path, ".")
	for _, p := range parts[:len(parts)-1] {
		fd := lookup(m.Descriptor(), p)
		if fd == nil {
			return errUnknownField
		}
		if fd.Kind() != protoreflect.MessageKind || fd.IsList() || fd.IsMap() {
			return fmt.Errorf("%s is not a message field", p)
		}
		m = m.Mutable(fd).Message()
	}
	fd := lookup(m.Descriptor(), parts[len(parts)-1])
	if fd == nil {
		return errUnknownField
	}
	return setField(m, fd, values)
}

// setField sets fd on m from values: every value is appended to a list
// field; a singular field takes the last value. Map fields cannot be set.
func setField(m protoreflect.Message, fd protoreflect.FieldDescriptor, values []string) error {
	switch {
	case fd.IsMap():
		return fmt.Errorf("map fields cannot be set from a path or query")
	case fd.IsList():
		list := m.Mutable(fd).List()
		for _, v := range values {
			pv, err := parse(fd, v, list.NewElement)
			if err != nil {
				return err
			}
			list.Append(pv)
		}
		return nil
	case len(values) == 0:
		return nil
	}
	pv, err := parse(fd, values[len(values)-1], func() protoreflect.Value { return m.NewField(fd) })
	if err != nil {
		return err
	}
	m.Set(fd, pv)
	return nil
}

// lookup finds the field of md with the proto or JSON name name.
func lookup(md protoreflect.MessageDescriptor, name string) protoreflect.FieldDescriptor {
	if fd := md.Fields().ByName(protoreflect.Name(name)); fd != nil {
		return fd
	}
	return md.Fields().ByJSONName(name)
}
