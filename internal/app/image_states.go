package app

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strconv"
	"strings"

	"github.com/nicolaskrawec/PicaGo/internal/render"
)

const imageStatesFileName = "image-views.json"

type persistedImageView struct {
	Alpha          float64
	FlipHorizontal bool
	FlipVertical   bool
	Rotation       int
	RotationAngle  float64
	MirrorScaleX   float64
	MirrorScaleY   float64
	Gamma          float64
	Exposure       float64
	Contrast       float64
}

func newPersistedImageView(view render.View) persistedImageView {
	return persistedImageView{
		Alpha:          view.Alpha,
		FlipHorizontal: view.FlipHorizontal,
		FlipVertical:   view.FlipVertical,
		Rotation:       view.Rotation,
		RotationAngle:  view.RotationAngle,
		MirrorScaleX:   view.MirrorScaleX,
		MirrorScaleY:   view.MirrorScaleY,
		Gamma:          view.Gamma,
		Exposure:       view.Exposure,
		Contrast:       view.Contrast,
	}
}

func (view persistedImageView) renderView() render.View {
	return render.View{
		Alpha:          view.Alpha,
		FlipHorizontal: view.FlipHorizontal,
		FlipVertical:   view.FlipVertical,
		Rotation:       view.Rotation,
		RotationAngle:  view.RotationAngle,
		MirrorScaleX:   view.MirrorScaleX,
		MirrorScaleY:   view.MirrorScaleY,
		Gamma:          view.Gamma,
		Exposure:       view.Exposure,
		Contrast:       view.Contrast,
	}
}

func loadImageViewStates() map[string]render.View {
	path, err := imageStatesPath()
	if err != nil {
		return make(map[string]render.View)
	}
	return readImageViewStates(path)
}

// readImageViewStates reads the persisted states. A corrupt file is moved
// aside so that a later save cannot erase every remembered view.
func readImageViewStates(path string) map[string]render.View {
	states := make(map[string]render.View)
	data, err := os.ReadFile(path)
	if err != nil {
		return states
	}
	var stored map[string]persistedImageView
	if json.Unmarshal(data, &stored) != nil {
		quarantineCorruptFile(path)
		return states
	}
	for key, state := range stored {
		if isImageViewStateKey(key) {
			states[key] = state.renderView()
		}
	}
	return states
}

// saveImageViewStates persists only the keys changed in this session
// (dirty), merged into the file's current content. Other PicaGo windows may
// have saved their own changes since this one started; rewriting the whole
// in-memory map would discard them. Nothing is written when nothing changed.
func saveImageViewStates(states map[string]render.View, dirty map[string]bool) error {
	if len(dirty) == 0 {
		return nil
	}
	path, err := imageStatesPath()
	if err != nil {
		return err
	}
	if err := writeImageViewStates(path, states, dirty); err != nil {
		return err
	}
	clear(dirty)
	return nil
}

func writeImageViewStates(path string, states map[string]render.View, dirty map[string]bool) error {
	merged := readImageViewStates(path)
	for key := range dirty {
		if state, ok := states[key]; ok {
			merged[key] = state
		} else {
			delete(merged, key)
		}
	}
	stored := make(map[string]persistedImageView, len(merged))
	for key, state := range merged {
		stored[key] = newPersistedImageView(state)
	}
	data, err := json.Marshal(stored)
	if err != nil {
		return err
	}
	return writeFileAtomic(path, append(data, '\n'))
}

func imageStatesPath() (string, error) {
	dir, err := os.UserConfigDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(dir, appConfigDirectory, imageStatesFileName), nil
}

func isImageViewStateKey(key string) bool {
	if !strings.HasPrefix(key, "fnv1a64:") || len(key) != len("fnv1a64:")+16 {
		return false
	}
	_, err := strconv.ParseUint(key[len("fnv1a64:"):], 16, 64)
	return err == nil
}
