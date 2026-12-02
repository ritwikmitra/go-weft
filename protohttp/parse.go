package protohttp

import (
	"encoding/base64"
	"fmt"
	"strconv"

	"google.golang.org/protobuf/reflect/protoreflect"
)

// parse converts s, a path or query value, to a value of fd's kind:
// numbers and bools in Go syntax, bytes as standard or URL-safe base64,
// enums by name or number, and messages (well-known types such as
// Timestamp and Duration) from their JSON string form. newValue makes the
// empty message to fill.
func parse(fd protoreflect.FieldDescriptor, s string, newValue func() protoreflect.Value) (protoreflect.Value, error) {
	switch fd.Kind() {
	case protoreflect.StringKind:
		return protoreflect.ValueOfString(s), nil
	case protoreflect.BoolKind:
		b, err := strconv.ParseBool(s)
		return protoreflect.ValueOfBool(b), err
	case protoreflect.Int32Kind, protoreflect.Sint32Kind, protoreflect.Sfixed32Kind:
		n, err := strconv.ParseInt(s, 10, 32)
		return protoreflect.ValueOfInt32(int32(n)), err
	case protoreflect.Int64Kind, protoreflect.Sint64Kind, protoreflect.Sfixed64Kind:
		n, err := strconv.ParseInt(s, 10, 64)
		return protoreflect.ValueOfInt64(n), err
	case protoreflect.Uint32Kind, protoreflect.Fixed32Kind:
		n, err := strconv.ParseUint(s, 10, 32)
		return protoreflect.ValueOfUint32(uint32(n)), err
	case protoreflect.Uint64Kind, protoreflect.Fixed64Kind:
		n, err := strconv.ParseUint(s, 10, 64)
		return protoreflect.ValueOfUint64(n), err
	case protoreflect.FloatKind:
		f, err := strconv.ParseFloat(s, 32)
		return protoreflect.ValueOfFloat32(float32(f)), err
	case protoreflect.DoubleKind:
		f, err := strconv.ParseFloat(s, 64)
		return protoreflect.ValueOfFloat64(f), err
	case protoreflect.BytesKind:
		return parseBytes(s)
	case protoreflect.EnumKind:
		return parseEnum(fd.Enum(), s)
	case protoreflect.MessageKind:
		return parseMessage(s, newValue())
	}
	return protoreflect.Value{}, fmt.Errorf("unsupported field kind %s", fd.Kind())
}

// parseBytes decodes standard base64, falling back to URL-safe base64.
func parseBytes(s string) (protoreflect.Value, error) {
	b, err := base64.StdEncoding.DecodeString(s)
	if err != nil {
		b, err = base64.URLEncoding.DecodeString(s)
	}
	return protoreflect.ValueOfBytes(b), err
}

// parseEnum accepts a value name of ed or a number.
func parseEnum(ed protoreflect.EnumDescriptor, s string) (protoreflect.Value, error) {
	if ev := ed.Values().ByName(protoreflect.Name(s)); ev != nil {
		return protoreflect.ValueOfEnum(ev.Number()), nil
	}
	n, err := strconv.ParseInt(s, 10, 32)
	if err != nil {
		return protoreflect.Value{}, fmt.Errorf("%q is not a value of %s", s, ed.FullName())
	}
	return protoreflect.ValueOfEnum(protoreflect.EnumNumber(n)), nil
}

// parseMessage fills v, an empty message value, from s as a JSON string,
// the form well-known types such as Timestamp, Duration and wrappers
// accept.
func parseMessage(s string, v protoreflect.Value) (protoreflect.Value, error) {
	if err := UnmarshalOptions.Unmarshal([]byte(strconv.Quote(s)), v.Message().Interface()); err != nil {
		return protoreflect.Value{}, err
	}
	return v, nil
}
