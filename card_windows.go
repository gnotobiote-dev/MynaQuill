//go:build windows

package main

import (
	"fmt"
	"syscall"
	"unsafe"
)

var (
	scard        = syscall.NewLazyDLL("winscard.dll")
	pEstablish   = scard.NewProc("SCardEstablishContext")
	pRelease     = scard.NewProc("SCardReleaseContext")
	pList        = scard.NewProc("SCardListReadersW")
	pConnect     = scard.NewProc("SCardConnectW")
	pDisconnect  = scard.NewProc("SCardDisconnect")
	pBegin       = scard.NewProc("SCardBeginTransaction")
	pEnd         = scard.NewProc("SCardEndTransaction")
	pTransmit    = scard.NewProc("SCardTransmit")
	shell32      = syscall.NewLazyDLL("shell32.dll")
	pShellExec   = shell32.NewProc("ShellExecuteW")
	user32       = syscall.NewLazyDLL("user32.dll")
	pMessageBoxW = user32.NewProc("MessageBoxW")
)

type winCard struct {
	ctx, h uintptr
	proto  uint32
}

type ioRequest struct{ Protocol, PciLength uint32 }

func scErr(what string, rc uintptr) error {
	m := map[uint32]string{
		0x8010001D: "Windowsのスマートカードサービスが動いていません。カードリーダーを接続してからやり直してください。",
		0x8010002E: "カードリーダーが見つかりません。",
		0x80100069: "途中でカードが離れました。置いたままにしてやり直してください。",
		0x8010000B: "ほかのソフトがカードを使用中です。そのソフトを閉じてやり直してください。",
		0x80100068: "カードがリセットされました。置き直してやり直してください。",
	}[uint32(rc)]
	if m == "" {
		m = fmt.Sprintf("%sに失敗しました(0x%08X)", what, uint32(rc))
	}
	return fmt.Errorf("%s", m)
}

func establish() (uintptr, error) {
	var ctx uintptr
	if rc, _, _ := pEstablish.Call(0, 0, 0, uintptr(unsafe.Pointer(&ctx))); uint32(rc) != 0 {
		return 0, scErr("カードリーダーの準備", rc)
	}
	return ctx, nil
}

func listReaders() ([]string, error) {
	if err := scard.Load(); err != nil {
		return nil, err
	}
	ctx, err := establish()
	if err != nil {
		return nil, err
	}
	defer pRelease.Call(ctx)
	var n uint32
	rc, _, _ := pList.Call(ctx, 0, 0, uintptr(unsafe.Pointer(&n)))
	if uint32(rc) == 0x8010002E || (uint32(rc) == 0 && n < 2) {
		return nil, nil
	}
	if uint32(rc) != 0 {
		return nil, scErr("カードリーダーの一覧取得", rc)
	}
	buf := make([]uint16, n)
	if rc, _, _ = pList.Call(ctx, 0, uintptr(unsafe.Pointer(&buf[0])), uintptr(unsafe.Pointer(&n))); uint32(rc) != 0 {
		return nil, scErr("カードリーダーの一覧取得", rc)
	}
	var out []string
	for s, i := 0, 0; i < len(buf); i++ {
		if buf[i] == 0 {
			if i > s {
				out = append(out, syscall.UTF16ToString(buf[s:i]))
			}
			s = i + 1
		}
	}
	return out, nil
}

// openCard はカードが無いとき (nil, nil) を返す。
func openCard(reader string) (Card, error) {
	ctx, err := establish()
	if err != nil {
		return nil, err
	}
	name, err := syscall.UTF16PtrFromString(reader)
	if err != nil {
		pRelease.Call(ctx)
		return nil, err
	}
	c := &winCard{ctx: ctx}
	rc, _, _ := pConnect.Call(ctx, uintptr(unsafe.Pointer(name)), 2 /*SHARED*/, 3 /*T0|T1*/, uintptr(unsafe.Pointer(&c.h)), uintptr(unsafe.Pointer(&c.proto)))
	if uint32(rc) != 0 {
		pRelease.Call(ctx)
		switch uint32(rc) {
		case 0x8010000C, 0x80100069, 0x80100066, 0x80100009, 0x80100017: // カード無し・反応無し・リーダー不通
			return nil, nil
		}
		return nil, scErr("カードへの接続", rc)
	}
	if rc, _, _ = pBegin.Call(c.h); uint32(rc) != 0 {
		pDisconnect.Call(c.h, 0)
		pRelease.Call(ctx)
		return nil, scErr("カードの確保", rc)
	}
	return c, nil
}

func (c *winCard) Transmit(apdu []byte) ([]byte, error) {
	pci := ioRequest{c.proto, 8}
	buf := make([]byte, 1024)
	n := uint32(len(buf))
	rc, _, _ := pTransmit.Call(c.h, uintptr(unsafe.Pointer(&pci)), uintptr(unsafe.Pointer(&apdu[0])), uintptr(len(apdu)), 0, uintptr(unsafe.Pointer(&buf[0])), uintptr(unsafe.Pointer(&n)))
	if uint32(rc) != 0 {
		return nil, scErr("カードとの通信", rc)
	}
	return buf[:n], nil
}

// Close はカードをリセットして終える。パスワード照合済みの状態を残さない。
func (c *winCard) Close() {
	pEnd.Call(c.h, 1)
	pDisconnect.Call(c.h, 1)
	pRelease.Call(c.ctx)
}

func openBrowser(url string) {
	u, _ := syscall.UTF16PtrFromString(url)
	v, _ := syscall.UTF16PtrFromString("open")
	pShellExec.Call(0, uintptr(unsafe.Pointer(v)), uintptr(unsafe.Pointer(u)), 0, 0, 1)
}

func fatalBox(s string) {
	t, _ := syscall.UTF16PtrFromString(s)
	h, _ := syscall.UTF16PtrFromString("MynaQuill")
	pMessageBoxW.Call(0, uintptr(unsafe.Pointer(t)), uintptr(unsafe.Pointer(h)), 0x10)
}
