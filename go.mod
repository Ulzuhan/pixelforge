module github.com/Ulzuhan/pixelforge

// 1.27.4, the same toolchain as TabUp, SecretDrop, QR Forge and DocDrop.
// Standard library only.
go 1.27.4

// node_modules holds the interface's npm dependencies, and some of them ship Go
// files: they are not part of this module's ./... .
ignore ./node_modules
