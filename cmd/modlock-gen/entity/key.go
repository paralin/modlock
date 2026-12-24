package entity

import "github.com/paralin/modlock/src/host_app/dump"

// keyValues maps each key type a library can set to how its value travels: as a
// case of EntityValue, or as angles, which travel as a vector of pitch, yaw and
// roll. A key of another type, an array or an entity handle, has no typed
// option.
var keyValues = map[dump.KeyType]string{
	dump.KeyType_KEY_TYPE_BOOLEAN:                     "boolean",
	dump.KeyType_KEY_TYPE_INT16:                       "integer",
	dump.KeyType_KEY_TYPE_INT32:                       "integer",
	dump.KeyType_KEY_TYPE_UINT8:                       "integer",
	dump.KeyType_KEY_TYPE_UINT16:                      "integer",
	dump.KeyType_KEY_TYPE_UINT32:                      "integer",
	dump.KeyType_KEY_TYPE_TICK:                        "integer",
	dump.KeyType_KEY_TYPE_FLOAT32:                     "number",
	dump.KeyType_KEY_TYPE_TIME:                        "number",
	dump.KeyType_KEY_TYPE_STRING:                      "text",
	dump.KeyType_KEY_TYPE_UTLSTRING:                   "text",
	dump.KeyType_KEY_TYPE_UTLSTRINGTOKEN:              "text",
	dump.KeyType_KEY_TYPE_GLOBALSYMBOL:                "text",
	dump.KeyType_KEY_TYPE_SOUNDNAME:                   "text",
	dump.KeyType_KEY_TYPE_HMATERIAL:                   "text",
	dump.KeyType_KEY_TYPE_HMODEL:                      "text",
	dump.KeyType_KEY_TYPE_HRENDERTEXTURE:              "text",
	dump.KeyType_KEY_TYPE_HPARTICLESYSTEMDEFINITION:   "text",
	dump.KeyType_KEY_TYPE_HPOSTPROCESSING:             "text",
	dump.KeyType_KEY_TYPE_VECTOR:                      "vector",
	dump.KeyType_KEY_TYPE_POSITION_VECTOR:             "vector",
	dump.KeyType_KEY_TYPE_DIRECTION_VECTOR_WORLDSPACE: "vector",
	dump.KeyType_KEY_TYPE_NETWORK_QUANTIZED_VECTOR:    "vector",
	dump.KeyType_KEY_TYPE_COLOR32:                     "color",
	dump.KeyType_KEY_TYPE_QANGLE:                      "angles",
	dump.KeyType_KEY_TYPE_QANGLE_WORLDSPACE:           "angles",
}

// Key is one spawn key value a library sets through a typed option.
type Key struct {
	// Name is the key, such as rendercolor.
	Name string
	// Value is how the key's value travels, as keyValues gives it.
	Value string
}
