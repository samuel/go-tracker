module github.com/samuel/gomod

go 1.27.0

require (
	github.com/ebitengine/oto/v3 v3.5.1
	samuelks.com/dsp v0.0.0-20261108210122-bdd22bf3d62a
	samuelks.com/wave v0.0.0-00010101000000-000000000000
)

require (
	github.com/ebitengine/purego v0.11.3 // indirect
	github.com/jfreymuth/pulse v0.1.3 // indirect
	golang.org/x/sys v0.49.0 // indirect
)

replace samuelks.com/wave => ../go-wave
