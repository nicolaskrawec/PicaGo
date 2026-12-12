module github.com/nicolaskrawec/PicaGo

go 1.26.4

require (
	github.com/bep/imagemeta v1.0.0
	github.com/fsnotify/fsnotify v1.10.1
	github.com/gen2brain/jpegn v0.6.1
	github.com/hajimehoshi/ebiten/v2 v2.10.6
	golang.org/x/image v0.45.0
	golang.org/x/sys v0.47.0
)

require (
	github.com/ebitengine/gomobile v0.0.0-20260820040257-d11f821a26a6 // indirect
	github.com/ebitengine/hideconsole v1.0.0 // indirect
	github.com/ebitengine/purego v0.11.3 // indirect
	golang.org/x/sync v0.22.0 // indirect
	golang.org/x/text v0.41.0 // indirect
)

// Modified copy with faster 4:2:2 upsampling and EXIF rotation, see third_party/jpegn/PICAGO.md.
replace github.com/gen2brain/jpegn => ./third_party/jpegn
