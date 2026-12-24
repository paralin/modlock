package vulkan

import "unsafe"

// bool32 is Vulkan's true.
const bool32 uint32 = 1

// features2 is VkPhysicalDeviceFeatures2.
type features2 struct {
	kind     uint32
	next     unsafe.Pointer
	features [55]uint32
}

// featureInt64 is shaderInt64's position in VkPhysicalDeviceFeatures.
const featureInt64 = 40

// features12 is VkPhysicalDeviceVulkan12Features.
type features12 struct {
	kind     uint32
	next     unsafe.Pointer
	features [47]uint32
}

// The positions of the Vulkan 1.2 features the shaders use.
const (
	featureScalarLayout  = 31
	featureBufferAddress = 38
)

// structureFeatures is VkPhysicalDeviceAccelerationStructureFeaturesKHR.
type structureFeatures struct {
	kind     uint32
	next     unsafe.Pointer
	features [5]uint32
}

// rayQueryFeatures is VkPhysicalDeviceRayQueryFeaturesKHR.
type rayQueryFeatures struct {
	kind     uint32
	next     unsafe.Pointer
	rayQuery uint32
}
