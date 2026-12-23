package spanner

import (
	"bytes"
	"context"
	"slices"
	"testing"

	"google.golang.org/genproto/googleapis/api/annotations"
	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/types/descriptorpb"
)

func TestFieldBehaviorOnlySkipsSpannerDDL(t *testing.T) {
	stored := testDescriptorFile()
	stored.MessageType[0].NestedType = []*descriptorpb.DescriptorProto{{
		Name: proto.String("Detail"),
		Field: []*descriptorpb.FieldDescriptorProto{{
			Name: proto.String("note"), Number: proto.Int32(1),
			Type:  descriptorpb.FieldDescriptorProto_TYPE_STRING.Enum(),
			Label: descriptorpb.FieldDescriptorProto_LABEL_OPTIONAL.Enum(),
		}},
	}}
	desired := proto.Clone(stored).(*descriptorpb.FileDescriptorProto)
	event := desired.MessageType[0]
	for _, field := range []*descriptorpb.FieldDescriptorProto{event.Field[0], event.NestedType[0].Field[0]} {
		field.Options = &descriptorpb.FieldOptions{}
		proto.SetExtension(field.Options, annotations.E_FieldBehavior, []annotations.FieldBehavior{
			annotations.FieldBehavior_REQUIRED, annotations.FieldBehavior_IMMUTABLE,
		})
	}

	types := map[string]struct{}{"test.events.Event": {}, "test.events.Event.Detail": {}}
	raw := descriptorBytes(t, desired)
	plan := &Plan{FdsBytes: bytes.Clone(raw), desired: types, packageIDs: []string{"test.events"}}
	if err := plan.replan(&bundleSnapshot{Types: types, Descriptors: descriptorBytes(t, stored)}); err != nil {
		t.Fatal(err)
	}
	if plan.Statement() != "" || !slices.Equal(plan.Ignore, []string{"test.events.Event", "test.events.Event.Detail"}) {
		t.Fatalf("unexpected schema diff: %+v", plan.Diff)
	}
	if !bytes.Equal(raw, plan.FdsBytes) {
		t.Fatal("comparison changed the original descriptor bytes")
	}
	// A no-op deploy must return without calling Spanner.
	if info, err := plan.Deploy(context.Background()); err != nil || info == nil || !info.Done || info.Name != "operations/none" {
		t.Fatalf("Deploy() = %+v, %v", info, err)
	}
}

func TestFieldBehaviorPreservesOtherDifferences(t *testing.T) {
	for name, change := range map[string]func(*descriptorpb.FieldDescriptorProto){
		"number":     func(f *descriptorpb.FieldDescriptorProto) { f.Number = proto.Int32(2) },
		"packed":     func(f *descriptorpb.FieldDescriptorProto) { f.Options.Packed = proto.Bool(false) },
		"deprecated": func(f *descriptorpb.FieldDescriptorProto) { f.Options.Deprecated = proto.Bool(true) },
		"other extension": func(f *descriptorpb.FieldDescriptorProto) {
			proto.SetExtension(f.Options, annotations.E_ResourceReference, &annotations.ResourceReference{Type: "test.example/Item"})
		},
		"unknown option": func(f *descriptorpb.FieldDescriptorProto) {
			f.Options.ProtoReflect().SetUnknown([]byte{0x80, 0xb5, 0x18, 0x01})
		},
	} {
		t.Run(name, func(t *testing.T) {
			stored, desired := testDescriptorFile(), testDescriptorFile()
			field := desired.MessageType[0].Field[0]
			field.Options = &descriptorpb.FieldOptions{}
			proto.SetExtension(field.Options, annotations.E_FieldBehavior, []annotations.FieldBehavior{annotations.FieldBehavior_OPTIONAL})
			change(field)
			types := map[string]struct{}{"test.events.Event": {}}
			plan := &Plan{FdsBytes: descriptorBytes(t, desired), desired: types, packageIDs: []string{"test.events"}}
			if err := plan.replan(&bundleSnapshot{Types: types, Descriptors: descriptorBytes(t, stored)}); err != nil {
				t.Fatal(err)
			}
			if !slices.Equal(plan.Update, []string{"test.events.Event"}) {
				t.Fatalf("real change was skipped: %+v", plan.Diff)
			}
		})
	}
}
