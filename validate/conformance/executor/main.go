// Command executor answers protovalidate's conformance harness with weft's
// validation: a case whose message has generated checks (ValidateWeft) is
// checked by them; any other goes to weft/validate/protovalidate, exactly
// as validate.Middleware does at run time. With WEFT_CONFORMANCE_STATS set
// to a file, it appends how many cases each path answered.
package main

import (
	"fmt"
	"io"
	"log"
	"os"
	"strings"

	"buf.build/gen/go/bufbuild/protovalidate/protocolbuffers/go/buf/validate"
	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/reflect/protoreflect"
	"google.golang.org/protobuf/reflect/protoregistry"
	"google.golang.org/protobuf/types/known/anypb"

	weftvalidate "github.com/ritwikmitra/go-weft/validate"
	"github.com/ritwikmitra/go-weft/validate/conformance/gen/buf/validate/conformance/harness"
	"github.com/ritwikmitra/go-weft/validate/protovalidate"

	// The case messages register themselves; the executor finds them by name.
	_ "github.com/ritwikmitra/go-weft/validate/conformance/gen/buf/validate/conformance/cases"
	_ "github.com/ritwikmitra/go-weft/validate/conformance/gen/buf/validate/conformance/cases/custom_rules"
)

func main() {
	log.SetFlags(0)
	log.SetPrefix("[weft-conformance] ")
	req := &harness.TestConformanceRequest{}
	data, err := io.ReadAll(os.Stdin)
	if err != nil {
		log.Fatalf("read request: %v", err)
	}
	if err := proto.Unmarshal(data, req); err != nil {
		log.Fatalf("unmarshal request: %v", err)
	}
	resp := &harness.TestConformanceResponse{Results: map[string]*harness.TestResult{}}
	var generated, engine int
	for name, c := range req.GetCases() {
		res, usedGenerated := testCase(c)
		resp.Results[name] = res
		if usedGenerated {
			generated++
		} else {
			engine++
		}
	}
	writeStats(generated, engine)
	out, err := proto.Marshal(resp)
	if err != nil {
		log.Fatalf("marshal response: %v", err)
	}
	if _, err := os.Stdout.Write(out); err != nil {
		log.Fatalf("write response: %v", err)
	}
}

// testCase validates one case and reports whether generated checks did.
func testCase(c *anypb.Any) (*harness.TestResult, bool) {
	name := protoreflect.FullName(c.GetTypeUrl()[strings.LastIndexByte(c.GetTypeUrl(), '/')+1:])
	mt, err := protoregistry.GlobalTypes.FindMessageByName(name)
	if err != nil {
		return unexpected("unknown message %s: %v", name, err), false
	}
	msg := mt.New().Interface()
	if err := anypb.UnmarshalTo(c, msg, proto.UnmarshalOptions{}); err != nil {
		return unexpected("unmarshal %s: %v", name, err), false
	}
	var vs []weftvalidate.Violation
	checker, generated := msg.(weftvalidate.Checker)
	if generated {
		vs = checker.ValidateWeft()
	} else if vs, err = protovalidate.Engine().Check(msg); err != nil {
		return &harness.TestResult{Result: &harness.TestResult_RuntimeError{RuntimeError: err.Error()}}, false
	}
	if len(vs) == 0 {
		return &harness.TestResult{Result: &harness.TestResult_Success{Success: true}}, generated
	}
	out, err := toProto(mt.Descriptor(), vs)
	if err != nil {
		return unexpected("%s: %v", name, err), generated
	}
	return &harness.TestResult{Result: &harness.TestResult_ValidationError{ValidationError: out}}, generated
}

// toProto converts weft's violations into protovalidate's, resolving the
// string paths against the message and buf.validate.FieldRules.
func toProto(md protoreflect.MessageDescriptor, vs []weftvalidate.Violation) (*validate.Violations, error) {
	rulesDesc := (&validate.FieldRules{}).ProtoReflect().Descriptor()
	out := &validate.Violations{}
	for _, v := range vs {
		pv := &validate.Violation{}
		if v.Field != "" {
			f, err := Unmarshal(md, v.Field)
			if err != nil {
				return nil, fmt.Errorf("field path %q: %w", v.Field, err)
			}
			pv.SetField(f)
		}
		if v.Rule != "" {
			r, err := Unmarshal(rulesDesc, v.Rule)
			if err != nil {
				return nil, fmt.Errorf("rule path %q: %w", v.Rule, err)
			}
			pv.SetRule(r)
		}
		pv.SetRuleId(v.RuleID)
		pv.SetMessage(v.Message)
		if v.ForKey {
			pv.SetForKey(true)
		}
		out.SetViolations(append(out.GetViolations(), pv))
	}
	return out, nil
}

func unexpected(format string, args ...any) *harness.TestResult {
	return &harness.TestResult{Result: &harness.TestResult_UnexpectedError{UnexpectedError: fmt.Sprintf(format, args...)}}
}

// writeStats appends the case counts to $WEFT_CONFORMANCE_STATS.
func writeStats(generated, engine int) {
	path := os.Getenv("WEFT_CONFORMANCE_STATS")
	if path == "" {
		return
	}
	f, err := os.OpenFile(path, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o644)
	if err != nil {
		return
	}
	defer func() { _ = f.Close() }()
	_, _ = fmt.Fprintf(f, "%d %d\n", generated, engine)
}
