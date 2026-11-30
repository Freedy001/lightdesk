package platform

type MemoryPressure int32

const (
	MemoryNormal MemoryPressure = iota
	MemoryWarning
	MemoryCritical
)
