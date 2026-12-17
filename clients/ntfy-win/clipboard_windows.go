package main

import (
	"fmt"
	"runtime"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"
)

// copyToClipboard writes text with the Win32 clipboard API, not via a shell
// command. The client is a GUI process, so a failure here is only visible in
// the log or a follow-up toast.
func copyToClipboard(text string) error {
	if text == "" {
		return fmt.Errorf("没有可复制的内容")
	}
	u, err := windows.UTF16FromString(text)
	if err != nil {
		return err
	}

	var lastErr error
	for i := 0; i < 5; i++ {
		if err := copyClipboardOnce(u); err == nil {
			return nil
		} else {
			lastErr = err
		}
		if i < 4 {
			time.Sleep(30 * time.Millisecond)
		}
	}
	return lastErr
}

func copyClipboardOnce(u []uint16) error {
	if r, _, callErr := procOpenClipboard.Call(0); r == 0 {
		return fmt.Errorf("打开剪贴板失败：%w", apiErrno(callErr))
	}
	defer procCloseClipboard.Call()

	if r, _, callErr := procEmptyClipboard.Call(); r == 0 {
		return fmt.Errorf("清空剪贴板失败：%w", apiErrno(callErr))
	}

	size := uintptr(len(u)) * 2
	h, _, callErr := procGlobalAlloc.Call(gmemMoveable, size)
	if h == 0 {
		return fmt.Errorf("分配剪贴板内存失败：%w", apiErrno(callErr))
	}
	ptr, _, callErr := procGlobalLock.Call(h)
	if ptr == 0 {
		_, _, _ = procGlobalFree.Call(h)
		return fmt.Errorf("锁定剪贴板内存失败：%w", apiErrno(callErr))
	}
	source := unsafe.Pointer(&u[0])
	_, _, _ = procRtlMoveMemory.Call(ptr, uintptr(source), size)
	_, _, _ = procGlobalUnlock.Call(h)
	runtime.KeepAlive(u)
	runtime.KeepAlive(source)

	if r, _, callErr := procSetClipboardData.Call(cfUnicodeText, h); r == 0 {
		_, _, _ = procGlobalFree.Call(h)
		return fmt.Errorf("写入剪贴板失败：%w", apiErrno(callErr))
	}
	// After SetClipboardData succeeds the system owns h. Do not free it.
	return nil
}

func (a *application) copyCode(code string) {
	if err := copyToClipboard(code); err != nil {
		a.logf("复制验证码失败：%v", err)
		a.enqueueToast(toastRequest{
			Title: "复制验证码失败",
			Body:  "剪贴板暂时被其他程序占用，请再点一次“复制验证码”。",
		})
	}
}
