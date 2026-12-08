package nodeengine

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strconv"

	"github.com/paketo-buildpacks/packit/v2"
)

// With BP_NODE_EXCLUDE_BUNDLED_NPM=true, the bundled npm moves from the "node" layer to its own "npm" layer.
const (
	ExcludeBundledNpmEnv = "BP_NODE_EXCLUDE_BUNDLED_NPM"
	ExcludeBundledNpmKey = "exclude-bundled-npm"
	NpmLayerName         = "npm"
)

var bundledNpmBins = []string{"npm", "npx"}

func checkExcludeBundledNpm() (bool, error) {
	value, ok := os.LookupEnv(ExcludeBundledNpmEnv)
	if !ok || value == "" {
		return false, nil
	}
	exclude, err := strconv.ParseBool(value)
	if err != nil {
		return false, fmt.Errorf("failed to parse %s value %s: %w", ExcludeBundledNpmEnv, value, err)
	}
	return exclude, nil
}

// Returns the build and launch flags of the "npm" layer.
func NpmLayerTypes(nodeBuild, npmBuild, npmLaunch, npmVersionSet bool) (build bool, launch bool) {
	return nodeBuild || npmBuild, npmLaunch && !npmVersionSet
}

// Reports whether the cached layers match the current exclusion setting and flags.
func IsNpmLayerReusable(nodeLayer, npmLayer packit.Layer, depChecksum string, exclude, build, launch bool) bool {
	cachedExclude, _ := nodeLayer.Metadata[ExcludeBundledNpmKey].(bool)
	if cachedExclude != exclude {
		return false
	}
	if !exclude || (!build && !launch) {
		return true
	}

	cachedChecksum, _ := npmLayer.Metadata[DepKey].(string)
	cachedBuild, buildFound := npmLayer.Metadata[BuildKey].(bool)
	cachedLaunch, launchFound := npmLayer.Metadata[LaunchKey].(bool)
	return cachedChecksum == depChecksum &&
		buildFound && cachedBuild == build &&
		launchFound && cachedLaunch == launch
}

// Moves npm and its bin links from the node layer to the npm layer.
func MoveBundledNpm(nodeLayerPath, npmLayerPath string) error {
	src := filepath.Join(nodeLayerPath, "lib", "node_modules", "npm")
	if _, err := os.Stat(src); errors.Is(err, os.ErrNotExist) {
		return nil
	} else if err != nil {
		return err
	}

	modulesDir := filepath.Join(npmLayerPath, "lib", "node_modules")
	if err := os.MkdirAll(modulesDir, 0o755); err != nil {
		return err
	}
	if err := os.Rename(src, filepath.Join(modulesDir, "npm")); err != nil {
		return fmt.Errorf("failed to move bundled npm: %w", err)
	}

	binDir := filepath.Join(npmLayerPath, "bin")
	if err := os.MkdirAll(binDir, 0o755); err != nil {
		return err
	}
	for _, name := range bundledNpmBins {
		link := filepath.Join(nodeLayerPath, "bin", name)
		target, err := os.Readlink(link)
		if errors.Is(err, os.ErrNotExist) {
			continue
		} else if err != nil {
			return err
		}
		if err := os.Remove(link); err != nil {
			return err
		}
		if err := os.Symlink(target, filepath.Join(binDir, name)); err != nil {
			return err
		}
	}
	return nil
}

// Deletes the bundled npm from the node layer.
func RemoveBundledNpm(nodeLayerPath string) error {
	if err := os.RemoveAll(filepath.Join(nodeLayerPath, "lib", "node_modules", "npm")); err != nil {
		return err
	}
	for _, name := range bundledNpmBins {
		if err := os.Remove(filepath.Join(nodeLayerPath, "bin", name)); err != nil && !errors.Is(err, os.ErrNotExist) {
			return err
		}
	}
	return nil
}
