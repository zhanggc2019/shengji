package minutes

import (
	"errors"
	"fmt"
	"runtime"
	"syscall"
	"unsafe"

	"github.com/go-ole/go-ole"
	"github.com/moutend/go-wca/pkg/wca"
	"golang.org/x/sys/windows"
)

// withAudioEnumerator keeps COM initialization, endpoint use and release on the same thread.
func withAudioEnumerator(run func(*wca.IMMDeviceEnumerator) error) error {
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	if err := ole.CoInitializeEx(0, ole.COINIT_MULTITHREADED); err != nil {
		var oleErr *ole.OleError
		if !errors.As(err, &oleErr) || oleErr.Code() != 1 {
			return fmt.Errorf("启动 Windows 音频: %w", err)
		}
	}
	defer ole.CoUninitialize()
	var en *wca.IMMDeviceEnumerator
	if err := wca.CoCreateInstance(wca.CLSID_MMDeviceEnumerator, 0, wca.CLSCTX_ALL, wca.IID_IMMDeviceEnumerator, &en); err != nil {
		return err
	}
	defer en.Release()
	return run(en)
}

// endpointID checks the HRESULT before accessing the pointer, including mid-enumeration unplug.
func endpointID(device *wca.IMMDevice) (string, error) {
	var id *uint16
	hr, _, _ := syscall.SyscallN(device.VTable().GetId, uintptr(unsafe.Pointer(device)), uintptr(unsafe.Pointer(&id)))
	if hr != 0 {
		return "", ole.NewError(hr)
	}
	if id == nil {
		return "", errors.New("未获取到音频设备 ID")
	}
	defer windows.CoTaskMemFree(unsafe.Pointer(id))
	return windows.UTF16PtrToString(id), nil
}

// defaultEndpointID resolves the current default without opening a recording stream.
func defaultEndpointID(en *wca.IMMDeviceEnumerator, flow uint32) (string, error) {
	var device *wca.IMMDevice
	if err := en.GetDefaultAudioEndpoint(flow, wca.EConsole, &device); err != nil {
		return "", err
	}
	defer device.Release()
	return endpointID(device)
}

// endpointName reads the user-facing Windows audio device label.
func endpointName(device *wca.IMMDevice, fallback string) string {
	var store *wca.IPropertyStore
	if err := device.OpenPropertyStore(wca.STGM_READ, &store); err != nil {
		return fallback
	}
	defer store.Release()
	var label wca.PROPVARIANT
	if err := store.GetValue(&wca.PKEY_Device_FriendlyName, &label); err != nil || label.VT != ole.VT_LPWSTR || label.Val == 0 {
		return fallback
	}
	return label.String() // go-wca frees the underlying LPWSTR here.
}

// visitEndpoints limits selection to active devices of the requested input or output type.
func visitEndpoints(en *wca.IMMDeviceEnumerator, flow uint32, visit func(*wca.IMMDevice, string) bool) error {
	var devices *wca.IMMDeviceCollection
	if err := en.EnumAudioEndpoints(flow, wca.DEVICE_STATE_ACTIVE, &devices); err != nil {
		return err
	}
	defer devices.Release()
	var count uint32
	if err := devices.GetCount(&count); err != nil {
		return err
	}
	for i := range count {
		var device *wca.IMMDevice
		if err := devices.Item(i, &device); err != nil {
			continue
		}
		id, err := endpointID(device)
		done := err == nil && visit(device, id)
		device.Release()
		if done {
			break
		}
	}
	return nil
}

// captureDevices enumerates microphones and speakers without accessing their audio.
func captureDevices() (captureDeviceList, error) {
	list := captureDeviceList{Microphones: []captureDevice{}, Speakers: []captureDevice{}}
	err := withAudioEnumerator(func(en *wca.IMMDeviceEnumerator) error {
		for _, flow := range []uint32{wca.ECapture, wca.ERender} {
			current, _ := defaultEndpointID(en, flow)
			err := visitEndpoints(en, flow, func(device *wca.IMMDevice, id string) bool {
				entry := captureDevice{ID: id, Name: endpointName(device, id), Default: id == current}
				if flow == wca.ECapture {
					list.Microphones = append(list.Microphones, entry)
				} else {
					list.Speakers = append(list.Speakers, entry)
				}
				return false
			})
			if err != nil {
				return err
			}
		}
		return nil
	})
	return list, err
}

// selectedEndpoint never silently falls back to a different microphone or speaker.
func selectedEndpoint(en *wca.IMMDeviceEnumerator, flow uint32, requested string) (*wca.IMMDevice, error) {
	var selected *wca.IMMDevice
	err := visitEndpoints(en, flow, func(device *wca.IMMDevice, id string) bool {
		if requested != id {
			return false
		}
		device.AddRef()
		selected = device
		return true
	})
	if err != nil {
		return nil, err
	}
	if selected == nil {
		return nil, errors.New("所选音频设备不可用，请检查连接或重新选择设备")
	}
	return selected, nil
}
