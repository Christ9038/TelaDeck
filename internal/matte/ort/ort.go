// Package ort calls the ONNX Runtime C API without cgo: the library is opened
// at run time, so TelaDeck stays a single binary that builds anywhere.
package ort

// Tensor is a float32 tensor and its shape.
type Tensor struct {
	Data  []float32
	Shape []int64
}
