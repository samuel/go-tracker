module github.com/samuel/gomod

go 1.26.2

require (
	github.com/ebitengine/oto/v3 v3.4.0
	github.com/samuel/go-accelerate v0.0.0-20150111201639-5e89d2bb8379
	github.com/samuel/go-dsp v0.0.0-20240910171456-305488f64539
	github.com/samuel/go-wave v0.0.0-20180112204629-3ce1907a4765
	golang.org/x/text v0.36.0
)

require (
	github.com/ebitengine/purego v0.10.0 // indirect
	golang.org/x/sys v0.43.0 // indirect
)

replace github.com/samuel/go-dsp => ../go-dsp

replace github.com/samuel/go-accelerate => ../go-accelerate

replace github.com/samuel/go-wave => ../go-wave
