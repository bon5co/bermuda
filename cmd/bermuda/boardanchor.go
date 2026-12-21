package main

// Owner: s2 (runner on hc, S3.3). A no-op until that slice lands.

// hrdBoardAnchor is called when "bermuda board" starts and the function it
// returns when the board exits. Under the hc backend it will label the board's
// own terminal bermuda.anchor=1 and bermuda.board=1 so runs show up under it,
// and remove both on exit.
func hrdBoardAnchor() (release func()) { return func() {} }
