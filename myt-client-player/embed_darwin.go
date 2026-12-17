//go:build darwin

package main

import _ "embed"

//go:embed ffdecode.dylib
var ffdecodeDLL []byte

//go:embed metalrender.dylib
var metalrenderDLL []byte

//go:embed camerapush.dylib
var camerapushDLL []byte
