package scriptc

// The instructions the fit writes or decodes.
const (
	// opUnreachable traps.
	opUnreachable = 0x00
	// opNop does nothing.
	opNop = 0x01
	// opBlock opens a block that br leaves.
	opBlock = 0x02
	// opLoop opens a block that br repeats.
	opLoop = 0x03
	// opIf runs a block when the operand is nonzero.
	opIf = 0x04
	// opElse opens the block run when opIf's operand is zero.
	opElse = 0x05
	// opEnd closes a block or the function.
	opEnd = 0x0b
	// opBr jumps to a block's label.
	opBr = 0x0c
	// opBrIf jumps to a block's label when the operand is nonzero.
	opBrIf = 0x0d
	// opBrTable jumps to the label the operand picks from a list.
	opBrTable = 0x0e
	// opReturn leaves the function.
	opReturn = 0x0f
	// opCall calls a function by index.
	opCall = 0x10
	// opCallIndirect calls a function of a table.
	opCallIndirect = 0x11
	// opReturnCall is opCall in place of the calling function.
	opReturnCall = 0x12
	// opReturnCallIndirect is opCallIndirect in place of the calling function.
	opReturnCallIndirect = 0x13
	// opDrop discards the operand.
	opDrop = 0x1a
	// opSelect chooses the first operand when the third is nonzero.
	opSelect = 0x1b
	// opSelectTyped is opSelect with its operands' types.
	opSelectTyped = 0x1c
	// opLocalGet pushes a local.
	opLocalGet = 0x20
	// opLocalSet pops into a local.
	opLocalSet = 0x21
	// opLocalTee stores into a local and keeps the operand.
	opLocalTee = 0x22
	// opGlobalGet pushes a global.
	opGlobalGet = 0x23
	// opGlobalSet pops into a global.
	opGlobalSet = 0x24
	// opTableGet pushes an element of a table.
	opTableGet = 0x25
	// opTableSet pops into an element of a table.
	opTableSet = 0x26
	// opI32Load loads an i32. It is the first load; the stores follow the loads.
	opI32Load = 0x28
	// opI32Load8U loads one byte.
	opI32Load8U = 0x2d
	// opI64Load32U loads four bytes into an i64.
	opI64Load32U = 0x35
	// opI32Store8 stores one byte.
	opI32Store8 = 0x3a
	// opI64Store32 stores four bytes of an i64. It is the last store.
	opI64Store32 = 0x3e
	// opMemorySize pushes the memory's size in pages.
	opMemorySize = 0x3f
	// opMemoryGrow adds pages and pushes the old size, or -1.
	opMemoryGrow = 0x40
	// opI32Const pushes an i32.
	opI32Const = 0x41
	// opI64Const pushes an i64.
	opI64Const = 0x42
	// opF32Const pushes an f32.
	opF32Const = 0x43
	// opF64Const pushes an f64.
	opF64Const = 0x44
	// opI32Eqz tests an i32 for zero. It is the first numeric instruction.
	opI32Eqz = 0x45
	// opI32Eq compares two i32s for equality.
	opI32Eq = 0x46
	// opI32LtU compares two i32s, unsigned.
	opI32LtU = 0x49
	// opI32GtU compares two i32s, unsigned.
	opI32GtU = 0x4b
	// opI32GeU compares two i32s, unsigned.
	opI32GeU = 0x4f
	// opI32Add adds two i32s.
	opI32Add = 0x6a
	// opI32Sub subtracts two i32s.
	opI32Sub = 0x6b
	// opI32Or ors two i32s.
	opI32Or = 0x72
	// opI32Shl shifts an i32 left.
	opI32Shl = 0x74
	// opI32ShrU shifts an i32 right, unsigned.
	opI32ShrU = 0x76
	// opI64Or ors two i64s.
	opI64Or = 0x84
	// opI64Shl shifts an i64 left.
	opI64Shl = 0x86
	// opI64Extend32S extends an i64's low half. It is the last numeric instruction.
	opI64Extend32S = 0xc4
	// opRefNull pushes a null reference.
	opRefNull = 0xd0
	// opRefIsNull tests a reference for null.
	opRefIsNull = 0xd1
	// opRefFunc pushes a reference to a function by index.
	opRefFunc = 0xd2
	// opPrefix opens an instruction that a second number names.
	opPrefix = 0xfc
	// blockVoid is the type of a block with no result.
	blockVoid = 0x40
)
