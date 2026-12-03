package main

import (
	"fmt"

	"google.golang.org/protobuf/compiler/protogen"
	"google.golang.org/protobuf/reflect/protoreflect"
)

// Engine modes, the plugin option validate_engine.
const (
	engineAuto = "auto" // generated checks, protovalidate for the rest
	engineOff  = "off"  // generated checks only; a rule outside them fails generation
	engineAll  = "all"  // protovalidate for every message with rules
)

// validationPlan is, for every message of the request, whether it has
// rules (its own or in messages it holds) and, if generated checks cannot
// cover it, why.
type validationPlan struct {
	mode   string // validate_engine: engineAuto, engineOff or engineAll
	rules  map[protoreflect.FullName]bool
	reason map[protoreflect.FullName]string
	gen    map[protoreflect.FullName]bool // in a file this run generates
}

// planValidation classifies every message of every file in p. A message
// needs protovalidate when its own rules do, when a message it holds does,
// or when a message it holds has rules but comes from a file this run
// does not generate (it has no generated checks to call).
func planValidation(p *protogen.Plugin, mode string) validationPlan {
	vp := validationPlan{mode: mode, rules: map[protoreflect.FullName]bool{}, reason: map[protoreflect.FullName]string{}, gen: map[protoreflect.FullName]bool{}}
	var all []*protogen.Message
	for _, f := range p.Files {
		for _, m := range flatten(f.Messages) {
			all = append(all, m)
			vp.gen[m.Desc.FullName()] = f.Generate
			vp.rules[m.Desc.FullName()] = hasOwnRules(m.Desc)
			vp.reason[m.Desc.FullName()] = messageUnsupported(m.Desc)
		}
	}
	for changed := true; changed; {
		changed = false
		for _, m := range all {
			changed = vp.propagate(m) || changed
		}
	}
	return vp
}

// propagate updates m from the messages its fields hold and reports
// whether anything changed.
func (vp validationPlan) propagate(m *protogen.Message) bool {
	name := m.Desc.FullName()
	changed := false
	for _, f := range m.Fields {
		child := heldMessage(f)
		if child == nil || ignoredAlways(f.Desc) || heldIgnoredAlways(f.Desc) || !vp.rules[child.FullName()] {
			continue
		}
		if !vp.rules[name] {
			vp.rules[name], changed = true, true
		}
		if vp.reason[name] != "" {
			continue
		}
		switch {
		case !vp.gen[child.FullName()]:
			vp.reason[name] = fmt.Sprintf("field %s holds %s, which has rules but no generated checks", f.Desc.Name(), child.FullName())
		case vp.reason[child.FullName()] != "":
			vp.reason[name] = fmt.Sprintf("field %s holds %s (%s)", f.Desc.Name(), child.FullName(), vp.reason[child.FullName()])
		default:
			continue
		}
		changed = true
	}
	return changed
}

// generates reports whether m gets generated checks: it is in a generated
// file, has rules, and they are all in the generated subset.
func (vp validationPlan) generates(m *protogen.Message) bool {
	name := m.Desc.FullName()
	return vp.mode != engineAll && vp.gen[name] && vp.rules[name] && vp.reason[name] == ""
}

// engineMessages lists the request types of s that need protovalidate,
// each with its reason, for the generated plan.
func (vp validationPlan) engineMessages(s *protogen.Service) []string {
	var out []string
	seen := map[protoreflect.FullName]bool{}
	for _, m := range s.Methods {
		name := m.Input.Desc.FullName()
		if seen[name] || !vp.rules[name] {
			continue
		}
		seen[name] = true
		switch {
		case vp.mode == engineAll:
			out = append(out, string(name)+": validate_engine=all")
		case vp.reason[name] != "":
			out = append(out, string(name)+": "+vp.reason[name])
		case !vp.gen[name]:
			out = append(out, string(name)+": defined in a file without generated checks")
		}
	}
	return out
}

// heldMessage is the message type f holds directly, in a list, or as a
// map value; nil for scalars.
func heldMessage(f *protogen.Field) protoreflect.MessageDescriptor {
	fd := f.Desc
	if fd.IsMap() {
		fd = fd.MapValue()
	}
	return fd.Message()
}

// heldIgnoredAlways reports whether the rules on fd's items or map values
// say to never validate them, so the messages they hold are not checked.
func heldIgnoredAlways(fd protoreflect.FieldDescriptor) bool {
	r := fieldRules(fd)
	held := r.GetRepeated().GetItems()
	if fd.IsMap() {
		held = r.GetMap().GetValues()
	}
	return held.GetIgnore().String() == "IGNORE_ALWAYS"
}

// ignoredAlways reports whether fd's rules say to never validate it.
func ignoredAlways(fd protoreflect.FieldDescriptor) bool {
	return fieldRules(fd).GetIgnore().String() == "IGNORE_ALWAYS"
}

// flatten returns ms and every message nested in them.
func flatten(ms []*protogen.Message) []*protogen.Message {
	var out []*protogen.Message
	for _, m := range ms {
		out = append(out, m)
		out = append(out, flatten(m.Messages)...)
	}
	return out
}
