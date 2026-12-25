# go-webview2, patched for NetToolBox

Copy of [github.com/jchv/go-webview2](https://github.com/jchv/go-webview2) v0.0.0-20260205173254-56598839c808 (MIT, see LICENSE),
used through a `replace` in the root `go.mod`. Left out: `cmd/`, `.github/`.

Changes (marked "NetToolBox" in the code):

- `pkg/edge/comproc_go18.go`: success is decided by the HRESULT of a COM call, not by the thread's last error.
  Before, a stale `ERROR_IO_PENDING` made the program end without a window at random (10 of 24 starts in a test, 0 of 40 with this change).
- `pkg/edge/chromium.go`: a failed environment or controller makes `Embed` return false instead of ending the
  program (and is noticed at all on 64-bit Windows).
- `webview.go`: on failure the empty window is removed and nil returned; NetToolBox then opens the web browser.

Drop this copy when upstream has fixes for these.
