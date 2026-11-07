module github.com/samuel/gomod

go 1.26.2

require (
	github.com/ebitengine/oto/v3 v3.5.1
	github.com/samuel/go-dsp v0.0.0-20260920164338-3b9183961423
	github.com/samuel/go-wave v0.0.0-00010101000000-000000000000
	golang.org/x/text v0.43.0
)

require (
	github.com/ebitengine/purego v0.11.3 // indirect
	github.com/jfreymuth/pulse v0.1.3 // indirect
	golang.org/x/sys v0.49.0 // indirect
)

replace github.com/samuel/go-wave => ../go-wave
