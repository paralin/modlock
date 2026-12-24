package kv3

// kind is the stored type of a value, in the low bits of its type byte.
type kind byte

// The kinds of value, by the number a buffer stores. The short and auxiliary
// arrays count their items in one byte, and the constants store no value.
const (
	kindNull kind = iota + 1
	kindBool
	kindInt64
	kindUint64
	kindDouble
	kindString
	kindBlob
	kindArray
	kindObject
	kindTypedArray
	kindInt32
	kindUint32
	kindTrue
	kindFalse
	kindInt64Zero
	kindInt64One
	kindDoubleZero
	kindDoubleOne
	kindFloat
	kindInt16
	kindUint16
	kindInt8
	kindUint8
	kindShortTypedArray
	kindAuxiliaryTypedArray
	kindInt32Zero
	kindInt32One
)
