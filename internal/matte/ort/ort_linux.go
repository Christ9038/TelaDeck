package ort

import (
	"fmt"
	"runtime"
	"unsafe"

	"github.com/ebitengine/purego"
)

// Positions in the OrtApi function table (onnxruntime_c_api.h). The table only
// ever grows at its end, so these hold for every later release.
const (
	getErrorMessage                = 2
	createEnv                      = 3
	createSession                  = 7
	run                            = 9
	createSessionOptions           = 10
	sessionGetInputName            = 36
	sessionGetOutputName           = 37
	createTensorWithDataAsOrtValue = 49
	getTensorMutableData           = 51
	getTensorElementType           = 60
	getDimensionsCount             = 61
	getDimensions                  = 62
	getTensorTypeAndShape          = 65
	createCPUMemoryInfo            = 69
	allocatorFree                  = 76
	getAllocatorWithDefaultOptions = 78
	releaseStatus                  = 93
	releaseValue                   = 96
	releaseTensorTypeAndShapeInfo  = 99

	apiVersion   = 17
	elementFloat = 1
)

// Session is a loaded model running on the first visible NVIDIA GPU. It lives
// as long as the process, which is one matting run.
type Session struct {
	api                   unsafe.Pointer
	session, memory       unsafe.Pointer
	inputName, outputName unsafe.Pointer
}

func (s *Session) call(index int, args ...uintptr) error {
	fn := *(*uintptr)(unsafe.Add(s.api, index*int(unsafe.Sizeof(uintptr(0)))))
	status, _, _ := purego.SyscallN(fn, args...)
	if status == 0 || index == releaseValue || index == releaseStatus || index == releaseTensorTypeAndShapeInfo {
		return nil
	}
	msg := *(*uintptr)(unsafe.Add(s.api, getErrorMessage*int(unsafe.Sizeof(uintptr(0)))))
	p, _, _ := purego.SyscallN(msg, status)
	text := cString(*(*unsafe.Pointer)(unsafe.Pointer(&p)))
	s.call(releaseStatus, status)
	return fmt.Errorf("onnxruntime: %s", text)
}

func cString(p unsafe.Pointer) string {
	if p == nil {
		return ""
	}
	n := 0
	for *(*byte)(unsafe.Add(p, n)) != 0 {
		n++
	}
	return string(unsafe.Slice((*byte)(p), n))
}

func ptr[T any](p *T) uintptr { return uintptr(unsafe.Pointer(p)) }

// Open loads the runtime library and a model. A GPU that cannot be used is an
// error: on the CPU a clip would take hours and look like a hang.
func Open(library, model string) (*Session, error) {
	lib, err := purego.Dlopen(library, purego.RTLD_NOW|purego.RTLD_GLOBAL)
	if err != nil {
		return nil, fmt.Errorf("cannot load %s: %w", library, err)
	}
	cuda, err := purego.Dlsym(lib, "OrtSessionOptionsAppendExecutionProvider_CUDA")
	if err != nil {
		return nil, fmt.Errorf("%s is not a GPU build of ONNX Runtime", library)
	}
	var getBase func() unsafe.Pointer
	purego.RegisterLibFunc(&getBase, lib, "OrtGetApiBase")
	var getAPI func(uint32) unsafe.Pointer
	purego.RegisterFunc(&getAPI, *(*uintptr)(getBase()))
	s := &Session{api: getAPI(apiVersion)}
	if s.api == nil {
		return nil, fmt.Errorf("%s is too old: it has no API version %d", library, apiVersion)
	}

	var env, options unsafe.Pointer
	logName := []byte("teladeck\x00")
	if err := s.call(createEnv, 3 /* errors only */, ptr(&logName[0]), ptr(&env)); err != nil {
		return nil, err
	}
	if err := s.call(createSessionOptions, ptr(&options)); err != nil {
		return nil, err
	}
	if status, _, _ := purego.SyscallN(cuda, uintptr(options), 0); status != 0 {
		msg := *(*uintptr)(unsafe.Add(s.api, getErrorMessage*int(unsafe.Sizeof(uintptr(0)))))
		p, _, _ := purego.SyscallN(msg, status)
		return nil, fmt.Errorf("cannot use the GPU (CUDA 13 and cuDNN 9 for CUDA 13 libraries are needed): %s",
			cString(*(*unsafe.Pointer)(unsafe.Pointer(&p))))
	}
	path := append([]byte(model), 0)
	if err := s.call(createSession, uintptr(env), ptr(&path[0]), uintptr(options), ptr(&s.session)); err != nil {
		return nil, err
	}
	if err := s.call(createCPUMemoryInfo, 1 /* arena */, 0 /* default */, ptr(&s.memory)); err != nil {
		return nil, err
	}
	var allocator unsafe.Pointer
	if err := s.call(getAllocatorWithDefaultOptions, ptr(&allocator)); err != nil {
		return nil, err
	}
	if err := s.call(sessionGetInputName, uintptr(s.session), 0, uintptr(allocator), ptr(&s.inputName)); err != nil {
		return nil, err
	}
	// BiRefNet exports end in the refined mask; this export has that one output.
	if err := s.call(sessionGetOutputName, uintptr(s.session), 0, uintptr(allocator), ptr(&s.outputName)); err != nil {
		return nil, err
	}
	return s, nil
}

// Run feeds one tensor through the model and copies the first output.
func (s *Session) Run(in Tensor) (Tensor, error) {
	var pin runtime.Pinner
	defer pin.Unpin()
	pin.Pin(&in.Data[0])
	pin.Pin(&in.Shape[0])

	var input, output unsafe.Pointer
	err := s.call(createTensorWithDataAsOrtValue, uintptr(s.memory), ptr(&in.Data[0]), uintptr(len(in.Data)*4),
		ptr(&in.Shape[0]), uintptr(len(in.Shape)), elementFloat, ptr(&input))
	if err != nil {
		return Tensor{}, err
	}
	defer s.call(releaseValue, uintptr(input))
	// Run takes C arrays of names and values; one of each here.
	names := [2]unsafe.Pointer{s.inputName, s.outputName}
	pin.Pin(&names)
	if err := s.call(run, uintptr(s.session), 0, ptr(&names[0]), ptr(&input), 1, ptr(&names[1]), 1, ptr(&output)); err != nil {
		return Tensor{}, err
	}
	defer s.call(releaseValue, uintptr(output))

	var info unsafe.Pointer
	if err := s.call(getTensorTypeAndShape, uintptr(output), ptr(&info)); err != nil {
		return Tensor{}, err
	}
	defer s.call(releaseTensorTypeAndShapeInfo, uintptr(info))
	var kind int32
	var dims uintptr
	if err := s.call(getTensorElementType, uintptr(info), ptr(&kind)); err != nil {
		return Tensor{}, err
	}
	if kind != elementFloat {
		return Tensor{}, fmt.Errorf("the model returns element type %d, not float32", kind)
	}
	if err := s.call(getDimensionsCount, uintptr(info), ptr(&dims)); err != nil {
		return Tensor{}, err
	}
	if dims == 0 {
		return Tensor{}, fmt.Errorf("the model returns a scalar")
	}
	shape := make([]int64, dims)
	if err := s.call(getDimensions, uintptr(info), ptr(&shape[0]), dims); err != nil {
		return Tensor{}, err
	}
	n := int64(1)
	for _, d := range shape {
		n *= d
	}
	var data unsafe.Pointer
	if err := s.call(getTensorMutableData, uintptr(output), ptr(&data)); err != nil {
		return Tensor{}, err
	}
	return Tensor{Data: append([]float32(nil), unsafe.Slice((*float32)(data), n)...), Shape: shape}, nil
}
