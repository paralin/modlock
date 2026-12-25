package scriptc

// maxPanic is the longest panic message the panic sink logs, short enough
// that each length in its Log call fits a two-byte varint.
const maxPanic = 16000

// The panic sink's parameters and locals.
const (
	// panicMessage is the address of scriptc's panic message.
	panicMessage = iota
	// panicLength is the message's length.
	panicLength
	// panicAt is where the Log call begins, written backwards from the
	// message's copy.
	panicAt
	// panicEnd is the end of the Log call.
	panicEnd
	// panicIndex counts the bytes copied.
	panicIndex
	// panicByte is the byte being copied.
	panicByte
	// panicVarint is the length being encoded.
	panicVarint
)

// panicBody returns the sink that replaces scriptc.panic. scriptc's message
// opens with 0x01 and separates the text, the code and the symbol with
// 0x1f. The sink logs the message through hostCall as a Log call and traps.
// The library is poisoned by then and cannot allocate, so the sink builds
// the call in a page it grows past the heap. When memory is at its limit,
// as it is when the panic reports that the heap ran out, the sink builds the
// call over the memory's last page instead, or over its first when the
// message ends in the last: the instance never runs again after the trap, so
// nothing reads what the call overwrites.
func panicBody(hostCall uint32) *body {
	// Each step reads the locals those before it set.
	b := &body{locals: 5}
	b.trimPanic()
	b.placePanic()
	b.copyPanic()
	b.logPanic(hostCall)
	return b
}

// trimPanic drops the message's opening 0x01 and what is past its longest
// length.
func (b *body) trimPanic() {
	// Test whether a nonempty message opens with 0x01.
	b.get(panicLength)
	b.op(opIf, blockVoid)
	b.get(panicMessage)
	b.memory(opI32Load8U, 0, 0)
	b.i32(1)
	b.op(opI32Eq, opIf, blockVoid)

	// Drop the 0x01 when it does.
	b.add(panicMessage, 1)
	b.add(panicLength, -1)
	b.op(opEnd, opEnd)

	// Keep the message short enough for two-byte lengths.
	b.get(panicLength)
	b.i32(maxPanic)
	b.get(panicLength)
	b.i32(maxPanic)
	b.op(opI32LtU, opSelect)
	b.set(panicLength)
}

// placePanic finds the page to build the call in, then where in it the
// message's copy begins and ends.
func (b *body) placePanic() {
	// Grow a page for the call.
	b.i32(1)
	b.op(opMemoryGrow, 0)
	b.tee(panicAt)
	b.i32(-1)
	b.op(opI32Eq, opIf, blockVoid)

	// When memory cannot grow, take its last page.
	b.op(opMemorySize, 0)
	b.i32(1)
	b.op(opI32Sub)
	b.set(panicAt)

	// Take the first page when the message ends in the last.
	b.get(panicMessage, panicLength)
	b.op(opI32Add)
	b.get(panicAt)
	b.i32(16)
	b.op(opI32Shl, opI32GtU, opIf, blockVoid)
	b.i32(0)
	b.set(panicAt)
	b.op(opEnd, opEnd)

	// Place the message's copy 16 bytes into the page, past room for the
	// call's header.
	b.get(panicAt)
	b.i32(16)
	b.op(opI32Shl)
	b.i32(16)
	b.op(opI32Add)
	b.set(panicAt)

	// Find the end of the copy, which ends the call.
	b.get(panicAt, panicLength)
	b.op(opI32Add)
	b.set(panicEnd)
}

// copyPanic copies the message to its place, with its separators as spaces.
func (b *body) copyPanic() {
	// Loop over the message until every byte is copied.
	b.op(opBlock, blockVoid, opLoop, blockVoid)
	b.get(panicIndex, panicLength)
	b.op(opI32GeU)
	b.index(opBrIf, 1)

	// Address the copy's byte and load the message's.
	b.get(panicAt, panicIndex)
	b.op(opI32Add)
	b.i32(' ')
	b.get(panicMessage, panicIndex)
	b.op(opI32Add)
	b.memory(opI32Load8U, 0, 0)
	b.tee(panicByte)

	// Store a space in place of a 0x1f separator, or else the byte.
	b.get(panicByte)
	b.i32(0x1f)
	b.op(opI32Eq, opSelect)
	b.memory(opI32Store8, 0, 0)

	// Step to the next byte.
	b.add(panicIndex, 1)
	b.index(opBr, 0)
	b.op(opEnd, opEnd)
}

// logPanic writes the Log call's fields before the message's copy, passes the
// call to hostCall and traps.
func (b *body) logPanic(hostCall uint32) {
	// Write LogRequest.message's tag and length before the copy.
	b.get(panicLength)
	b.set(panicVarint)
	b.varint()
	b.prepend(0x0a)

	// Write Call.request's tag and the LogRequest's length before it.
	b.get(panicEnd, panicAt)
	b.op(opI32Sub)
	b.set(panicVarint)
	b.varint()
	b.prepend(0x12)

	// Write Call.method, "Log", first.
	for _, c := range []byte{'g', 'o', 'L', 3, 0x0a} {
		b.prepend(c)
	}

	// Hand the call to the host, then trap.
	b.get(panicAt, panicEnd, panicAt)
	b.op(opI32Sub)
	b.index(opCall, hostCall)
	b.op(opDrop, opUnreachable)
}

// prepend moves the panic sink's cursor back one byte and stores c there.
func (b *body) prepend(c byte) {
	b.add(panicAt, -1)
	b.get(panicAt)
	b.i32(int32(c))
	b.memory(opI32Store8, 0, 0)
}

// varint writes the panic sink's varint local before its cursor, in one byte
// below 128 and in two otherwise.
func (b *body) varint() {
	// Write a small length in one byte.
	b.get(panicVarint)
	b.i32(128)
	b.op(opI32LtU, opIf, blockVoid)
	b.add(panicAt, -1)
	b.get(panicAt, panicVarint)
	b.memory(opI32Store8, 0, 0)

	// Write a larger one's low seven bits with the continuation bit.
	b.op(opElse)
	b.add(panicAt, -2)
	b.get(panicAt, panicVarint)
	b.i32(0x80)
	b.op(opI32Or)
	b.memory(opI32Store8, 0, 0)

	// Write the rest in the second byte.
	b.get(panicAt, panicVarint)
	b.i32(7)
	b.op(opI32ShrU)
	b.memory(opI32Store8, 0, 1)
	b.op(opEnd)
}
