package schema

import (
	"strconv"
	"strings"

	"github.com/aperturerobotics/protobuf-go-lite/types/descriptorpb"
	"github.com/paralin/modlock/cmd/modlock-gen/lang"
	"github.com/paralin/modlock/src/wasm/sdk"
	"github.com/pkg/errors"
)

// The numbers of the descriptor fields a source path passes through, such as
// 4.2.2.0 for the first field of a file's third message.
const (
	fileMessage    = 4
	fileEnum       = 5
	fileService    = 6
	messageField   = 2
	messageNested  = 3
	messageEnum    = 4
	messageOneof   = 8
	enumValueField = 2
	serviceMethod  = 2
)

// service is one service of the schema.
type service struct {
	// doc is the service's comment.
	doc string
	// methods are its methods in declaration order.
	methods []*Method
}

// reader reads some files of a descriptor set.
type reader struct {
	// classes are the classes a field may hold.
	classes []*Class
	// ordered holds the messages in schema order.
	ordered []*Message
	// orderedEnums holds the enums in schema order.
	orderedEnums []*Enum
	// messages holds each message by its full name.
	messages map[string]*Message
	// enums holds each enum by its full name.
	enums map[string]*Enum
	// services holds the services of boundaryFile by name.
	services map[string]*service
	// declared holds the full name behind each short name.
	declared map[string]string
	// types holds the full name of the type of each field that has one.
	types map[*Field]string
	// file is the file being read.
	file *File
	// docs holds the comments of the file being read by source path.
	docs map[string]string
}

// newReader returns a reader that has read nothing.
func newReader() *reader {
	return &reader{
		classes:  newClasses(),
		messages: map[string]*Message{},
		enums:    map[string]*Enum{},
		services: map[string]*service{},
		declared: map[string]string{},
		types:    map[*Field]string{},
	}
}

// read reads the files of set that wanted accepts and resolves the types their
// fields name.
func (r *reader) read(set *descriptorpb.FileDescriptorSet, wanted func(*File) bool) error {
	// Read the declarations; a set lists each file after its imports.
	for _, f := range set.GetFile() {
		if r.file = newFile(f); !wanted(r.file) {
			continue
		}
		if err := r.readFile(f); err != nil {
			return errors.Wrap(err, r.file.Path)
		}
	}

	// Resolve the type and the class of each field.
	for _, m := range r.ordered {
		for _, f := range m.Fields {
			name := r.types[f]
			f.Message, f.Enum = r.messages[name], r.enums[name]
			if name != "" && f.Message == nil && f.Enum == nil {
				return errors.Errorf("field %s has unknown type %s", f.Name, name)
			}
			f.Class = classOf(r.classes, f)
		}
	}
	return nil
}

// newFile returns the file f describes.
func newFile(f *descriptorpb.FileDescriptorProto) *File {
	goPath, goName, _ := strings.Cut(f.GetOptions().GetGoPackage(), ";")
	return &File{Path: strings.TrimPrefix(f.GetName(), ModulePath+"/"), Package: f.GetPackage(), GoPath: goPath, GoName: goName}
}

// readFile reads the declarations of one file, and the services of boundaryFile.
func (r *reader) readFile(f *descriptorpb.FileDescriptorProto) error {
	// Read its messages and enums.
	r.docs = comments(f)
	for i, m := range f.GetMessageType() {
		if err := r.readMessage(m, "", "."+f.GetPackage(), at("", fileMessage, i)); err != nil {
			return err
		}
	}
	for i, e := range f.GetEnumType() {
		if err := r.readEnum(e, "", "."+f.GetPackage(), at("", fileEnum, i)); err != nil {
			return err
		}
	}

	// Read the boundary's services, whose messages the set lists before them.
	if r.file.Path != boundaryFile {
		return nil
	}
	for i, sd := range f.GetService() {
		path := at("", fileService, i)
		s := &service{doc: r.docs[path]}
		for j, md := range sd.GetMethod() {
			m := &Method{
				Name: md.GetName(), Doc: r.docs[at(path, serviceMethod, j)],
				Request: r.messages[md.GetInputType()], Response: r.messages[md.GetOutputType()],
				ReadOnly:   md.GetOptions().GetIdempotencyLevel() == descriptorpb.MethodOptions_NO_SIDE_EFFECTS,
				Deprecated: md.GetOptions().GetDeprecated(),
			}
			if m.Request == nil || m.Response == nil || md.GetClientStreaming() || md.GetServerStreaming() {
				return errors.Errorf("method %s.%s needs unary messages", sd.GetName(), m.Name)
			}
			if err := readMethodOptions(m, md.GetOptions()); err != nil {
				return errors.Wrapf(err, "method %s.%s", sd.GetName(), m.Name)
			}
			s.methods = append(s.methods, m)
		}
		r.services[sd.GetName()] = s
	}
	return nil
}

// readMessage reads one message at the source path path, with outer the
// libraries' prefix and scope the schema's for its name.
func (r *reader) readMessage(d *descriptorpb.DescriptorProto, outer, scope, path string) error {
	// Declare the message and its oneofs.
	m := &Message{
		Name: outer + d.GetName(), Full: scope + "." + d.GetName(), Doc: r.docs[path],
		File: r.file, MapEntry: d.GetOptions().GetMapEntry(),
	}
	if err := r.declare(m.Name, m.Full); err != nil {
		return err
	}
	r.messages[m.Full] = m
	r.ordered = append(r.ordered, m)
	oneofs := make([]*Oneof, len(d.GetOneofDecl()))
	for i, o := range d.GetOneofDecl() {
		oneofs[i] = &Oneof{Name: o.GetName(), Doc: r.docs[at(path, messageOneof, i)], Message: m}
	}

	// Read its fields. An optional field's own oneof is not one a mod sees.
	for i, fd := range d.GetField() {
		f := &Field{
			Name: fd.GetName(), Doc: r.docs[at(path, messageField, i)], Number: fd.GetNumber(),
			Kind:     strings.ToLower(strings.TrimPrefix(fd.GetType().String(), "TYPE_")),
			Repeated: fd.GetLabel() == descriptorpb.FieldDescriptorProto_LABEL_REPEATED,
			Optional: fd.GetProto3Optional(),
		}
		if err := readFieldOptions(f, fd.GetOptions()); err != nil {
			return errors.Wrapf(err, "field %s.%s", m.Name, f.Name)
		}
		r.types[f] = fd.GetTypeName()
		m.Fields = append(m.Fields, f)
		if fd.OneofIndex != nil && !f.Optional {
			f.Oneof = oneofs[fd.GetOneofIndex()]
			f.Oneof.Fields = append(f.Oneof.Fields, f)
		}
	}
	m.Oneofs = filter(oneofs, func(o *Oneof) bool { return len(o.Fields) != 0 })

	// Read what it nests.
	for i, nested := range d.GetNestedType() {
		if err := r.readMessage(nested, m.Name+"_", m.Full, at(path, messageNested, i)); err != nil {
			return err
		}
	}
	for i, nested := range d.GetEnumType() {
		if err := r.readEnum(nested, m.Name+"_", m.Full, at(path, messageEnum, i)); err != nil {
			return err
		}
	}
	return nil
}

// readEnum reads one enum as readMessage reads a message.
func (r *reader) readEnum(d *descriptorpb.EnumDescriptorProto, outer, scope, path string) error {
	// Declare the enum.
	e := &Enum{Name: outer + d.GetName(), Doc: r.docs[path], File: r.file}
	full := scope + "." + d.GetName()
	if err := r.declare(e.Name, full); err != nil {
		return err
	}
	r.enums[full] = e
	r.orderedEnums = append(r.orderedEnums, e)
	var err error
	if e.Table, err = option[sdk.Table](d.GetOptions(), optionTable); err != nil {
		return errors.Wrapf(err, "enum %s", e.Name)
	}

	// Read the values a mod names.
	prefix := lang.Snake(e.Name) + "_"
	for i, v := range d.GetValue() {
		if strings.HasSuffix(v.GetName(), "_UNKNOWN") {
			continue
		}
		value := &EnumValue{
			Name: v.GetName(), Short: strings.TrimPrefix(strings.ToLower(v.GetName()), prefix),
			Number: v.GetNumber(), Doc: r.docs[at(path, enumValueField, i)],
		}
		if err := readValueOptions(value, v.GetOptions()); err != nil {
			return errors.Wrapf(err, "value %s", value.Name)
		}
		e.Values = append(e.Values, value)
	}
	return nil
}

// readMethodOptions reads the options of m.
func readMethodOptions(m *Method, from options) (err error) {
	if m.Call, err = option[sdk.Call](from, optionCall); err != nil {
		return err
	}
	m.Event, err = option[sdk.Event](from, optionEvent)
	return err
}

// readFieldOptions reads the options of f.
func readFieldOptions(f *Field, from options) (err error) {
	// Leave an unmarked field an empty prop, so a reader need not look for one.
	if f.Prop, err = option[sdk.Prop](from, optionProp); err != nil {
		return err
	}
	if f.Prop == nil {
		f.Prop = &sdk.Prop{}
	}

	// Read the rest, which most fields lack.
	if f.Element, err = option[sdk.Element](from, optionInput); err != nil {
		return err
	}
	if f.Root, err = option[sdk.Root](from, optionRoot); err != nil {
		return err
	}
	if f.Report, err = option[sdk.Report](from, optionReport); err != nil {
		return err
	}
	answer, err := optionNumber(from, optionAnswer)
	f.Answer = sdk.Answer(answer)
	return err
}

// readValueOptions reads the options of v.
func readValueOptions(v *EnumValue, from options) (err error) {
	// Read each kind of mark; most values have none or one.
	if v.Token, err = option[sdk.Token](from, optionToken); err != nil {
		return err
	}
	if v.Element, err = option[sdk.Element](from, optionElement); err != nil {
		return err
	}
	if v.Shape, err = option[sdk.Shape](from, optionRule); err != nil {
		return err
	}
	v.Refusal, err = option[sdk.Refusal](from, optionRefusal)
	return err
}

// declare records the short name of a type, which no two packages may share,
// since the mod libraries name every type by it alone.
func (r *reader) declare(name, full string) error {
	if other, ok := r.declared[name]; ok {
		return errors.Errorf("%s and %s share the name %s", other, full, name)
	}
	r.declared[name] = full
	return nil
}

// at returns the source path of element i of the descriptor field number under
// path.
func at(path string, number, i int) string {
	if path != "" {
		path += "."
	}
	return path + strconv.Itoa(number) + "." + strconv.Itoa(i)
}

// comments returns the leading comment of each element of f by its source path.
func comments(f *descriptorpb.FileDescriptorProto) map[string]string {
	docs := map[string]string{}
	for _, location := range f.GetSourceCodeInfo().GetLocation() {
		// Skip an element without a comment.
		text := strings.TrimRight(location.GetLeadingComments(), "\n")
		if text == "" {
			continue
		}

		// Drop the space after each comment marker.
		lines := strings.Split(text, "\n")
		for i, line := range lines {
			lines[i] = strings.TrimRight(strings.TrimPrefix(line, " "), " ")
		}
		path := make([]string, len(location.GetPath()))
		for i, step := range location.GetPath() {
			path[i] = strconv.Itoa(int(step))
		}
		docs[strings.Join(path, ".")] = strings.Join(lines, "\n")
	}
	return docs
}
