package scriptc

import "github.com/pkg/errors"

// rewriteExpr copies one expression from r to out through its final end,
// replacing each function index an instruction names with function(index).
// It decodes the instructions scriptc emits: the core set with sign
// extension, saturating truncation, bulk memory, reference types and tail
// calls. Any other instruction fails the read, so no index is left stale.
func rewriteExpr(r *reader, out []byte, function func(uint32) uint32) []byte {
	for depth := 0; !r.done(); {
		// Copy the instruction up to an index it names, then the new index.
		start := r.pos
		op := r.byte()
		switch {
		case op == opCall || op == opReturnCall || op == opRefFunc:
			// The linker may pad an index, so copy only the bytes before it.
			at := r.pos
			index := r.u32()
			out = append(out, r.data[start:at]...)
			out = appendU32(out, function(index))
			continue
		case op == opBlock || op == opLoop || op == opIf:
			depth++
			r.blockType()
		case op == opEnd:
			if depth == 0 {
				return append(out, r.data[start:r.pos]...)
			}
			depth--
		case op == opBr || op == opBrIf || op == opRefNull || op >= opLocalGet && op <= opTableSet ||
			op == opMemorySize || op == opMemoryGrow:
			// These take one index: a label, a type, a local, a global, a
			// table or a memory.
			r.u32()
		case op == opBrTable:
			for range r.u32() + 1 {
				r.u32()
			}
		case op == opCallIndirect || op == opReturnCallIndirect:
			r.u32()
			r.u32()
		case op == opSelectTyped:
			r.bytes(int(r.u32()))
		case op >= opI32Load && op <= opI64Store32:
			r.memarg()
		case op == opI32Const || op == opI64Const:
			r.sleb()
		case op == opF32Const:
			r.bytes(4)
		case op == opF64Const:
			r.bytes(8)
		case op == opPrefix:
			r.prefixed()
		case op == opUnreachable || op == opNop || op == opElse || op == opReturn || op == opDrop || op == opSelect ||
			op == opRefIsNull || op >= opI32Eqz && op <= opI64Extend32S:
			// These take no immediates.
		default:
			r.fail(errors.Errorf("the module uses instruction 0x%02x, which the fit does not decode", op))
		}
		out = append(out, r.data[start:r.pos]...)
	}
	r.fail(errTruncated)
	return out
}

// blockType skips a block's type: empty, one value type, or a type index.
func (r *reader) blockType() {
	if b := r.peek(); b == blockVoid || (b >= 0x6f && b <= 0x7f) {
		r.byte()
		return
	}
	r.sleb()
}

// memarg skips a load's or a store's alignment, memory and offset.
func (r *reader) memarg() {
	if r.u32()&0x40 != 0 {
		r.u32()
	}
	r.u32()
}

// prefixed skips the immediates of an instruction under opPrefix:
// saturating truncation, bulk memory and table operations.
func (r *reader) prefixed() {
	switch op := r.u32(); {
	case op <= 7: // saturating truncation
	case op == 8 || op == 10 || op == 12 || op == 14: // memory.init, memory.copy, table.init, table.copy
		r.u32()
		r.u32()
	case op <= 17: // data.drop, memory.fill, elem.drop, table.grow, table.size, table.fill
		r.u32()
	default:
		r.fail(errors.Errorf("the module uses instruction 0xfc %d, which the fit does not decode", op))
	}
}
