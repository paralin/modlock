package scriptc

// body is a function body under construction.
type body struct {
	// locals is the number of i32 locals after the parameters.
	locals uint32
	// code holds the instructions, without the final end.
	code []byte
}

// op appends instructions and immediates that are single bytes.
func (b *body) op(ops ...byte) {
	b.code = append(b.code, ops...)
}

// index appends an instruction that takes one index, such as a call.
func (b *body) index(op byte, index uint32) {
	b.code = appendU32(append(b.code, op), index)
}

// i32 appends an i32 constant.
func (b *body) i32(v int32) {
	b.code = appendS32(append(b.code, opI32Const), v)
}

// memory appends a load or a store with its alignment and offset.
func (b *body) memory(op byte, align, offset uint32) {
	b.code = appendU32(appendU32(append(b.code, op), align), offset)
}

// encode appends the finished body, with its size and locals, to out.
func (b *body) encode(out []byte) []byte {
	var encoded []byte
	if b.locals == 0 {
		encoded = append(encoded, 0)
	} else {
		encoded = append(appendU32(append(encoded, 1), b.locals), 0x7f)
	}
	encoded = append(append(encoded, b.code...), opEnd)
	return append(appendU32(out, uint32(len(encoded))), encoded...)
}

// get pushes each local in order.
func (b *body) get(locals ...uint32) {
	for _, local := range locals {
		b.index(opLocalGet, local)
	}
}

// set pops into a local.
func (b *body) set(local uint32) {
	b.index(opLocalSet, local)
}

// tee stores into a local and keeps the operand.
func (b *body) tee(local uint32) {
	b.index(opLocalTee, local)
}

// add adds v to the i32 local.
func (b *body) add(local uint32, v int32) {
	b.get(local)
	b.i32(v)
	b.op(opI32Add)
	b.set(local)
}

// initBody returns _initialize's replacement, which runs the module's
// initializer and the library's init, then allocates the event wrapper's
// two out-slots and keeps their address in the slots global.
func initBody(initialize, init, alloc, slots uint32) *body {
	// Initialize the module and the library, then allocate the out-slots.
	b := &body{}
	b.index(opCall, initialize)
	b.index(opCall, init)
	b.i32(8)
	b.index(opCall, alloc)
	b.index(opGlobalSet, slots)
	return b
}

// eventBody returns modlock_event, which calls the event export with the
// call's size and the out-slots, then packs the reply's address and length
// as address<<32 | length. The reply stays in scriptc's result arena until
// the next event, after the host has read it.
func eventBody(event, slots uint32) *body {
	// Call the event export with its out-slots.
	b := &body{}
	b.get(0)
	b.index(opGlobalGet, slots)
	b.index(opGlobalGet, slots)
	b.i32(4)
	b.op(opI32Add)
	b.index(opCall, event)

	// Pack the address from the first slot and the length from the second.
	b.index(opGlobalGet, slots)
	b.memory(opI64Load32U, 2, 0)
	b.op(opI64Const, 32, opI64Shl)
	b.index(opGlobalGet, slots)
	b.memory(opI64Load32U, 2, 4)
	b.op(opI64Or)
	return b
}
