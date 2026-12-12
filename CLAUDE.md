# PicaGo

Desktop image viewer in Go with Ebitengine. Windows is the main target; the
release workflow also builds macOS and Linux packages.

## Working with the owner

- Reply in French.
- Commit only when asked. Commit messages are in English.
- The owner opens pull requests themselves: push the branch, then give the
  compare link and a suggested description in French.
- After a pull request is merged, offer to update `master` and delete the
  branch locally and on the remote; do it only once they agree.
- Releases: push a `vMAJOR.MINOR.PATCH` tag from `master`.
  `.github/workflows/release.yml` builds and publishes everything.

## Commands

- Tests: `go test ./...`, plus `go test .` in `third_party/jpegn`, also with
  `-tags noasm`, and `GOARCH=arm64 go vet .` there.
- Windows build: `.\scripts\build.ps1 -Targets windows/amd64,windows/arm64`
  (writes to `dist`).
- Decode benchmarks: `BenchmarkWorkload` in
  `internal/image/workload_bench_test.go`. Set `PICAGO_BENCH_GLOB` to a set of
  photos, for example `E:\photos2\DCIM\DSC028*.JPG` on the owner's main PC.
  Compare against a test binary of the previous code, run several times.

## Code

- `internal/app`: the viewer (window, input, navigation, thumbnails,
  comparison). Platform code uses `_windows.go` / `_other.go` files.
- `internal/image`: decoding, previews, EXIF thumbnails, GPU textures.
- `internal/render`: drawing and view geometry.
- Viewer state is in logical (device-independent) pixels; only drawing
  converts to physical pixels (see `internal/app/pixel_scale.go`).
- Photos are uploaded as unmanaged textures (off Ebitengine's atlas), in
  bands, and pushed to the GPU at once (`internal/image/texture.go`), to keep
  memory low.
- `third_party/jpegn` is a modified copy of github.com/gen2brain/jpegn, used
  through a `replace` in `go.mod`. Record every change in
  `third_party/jpegn/PICAGO.md` and test it in `picago_patch_test.go`.

## Files

- Files are checked out with CRLF line endings (`core.autocrlf=true`). Keep
  CRLF when editing with scripts, and check formatting with
  `tr -d '\r' < file | gofmt -l`.
- `plan.md` is the original specification, kept for reference.
