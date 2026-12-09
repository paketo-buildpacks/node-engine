package integration

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/paketo-buildpacks/occam"
	"github.com/sclevine/spec"

	. "github.com/onsi/gomega"
	. "github.com/paketo-buildpacks/occam/matchers"
)

func testExcludeBundledNpm(t *testing.T, context spec.G, it spec.S) {
	var (
		Expect = NewWithT(t).Expect

		docker  occam.Docker
		pack    occam.Pack
		layerID string

		imageIDs map[string]struct{}
		name     string
		source   string
	)

	build := func(app string, env map[string]string) (occam.Image, fmt.Stringer) {
		var err error
		source, err = occam.Source(filepath.Join("testdata", app))
		Expect(err).NotTo(HaveOccurred())

		image, logs, err := pack.WithNoColor().Build.
			WithPullPolicy("never").
			WithBuildpacks(
				settings.Buildpacks.NodeEngine.Online,
				settings.Buildpacks.BuildPlan.Online,
			).
			WithEnv(env).
			Execute(name, source)
		Expect(err).NotTo(HaveOccurred(), logs.String)

		imageIDs[image.ID] = struct{}{}
		return image, logs
	}

	// exists reports whether the path is present in the image.
	exists := func(image occam.Image, path string) bool {
		output, err := exec.Command("docker", "run", "--rm", "--entrypoint", "launcher", image.ID,
			fmt.Sprintf("if [ -e %s ]; then echo present; else echo missing; fi", path)).CombinedOutput()
		Expect(err).NotTo(HaveOccurred(), string(output))
		return strings.Contains(string(output), "present")
	}

	it.Before(func() {
		var err error
		name, err = occam.RandomName()
		Expect(err).NotTo(HaveOccurred())

		docker = occam.NewDocker()
		pack = occam.NewPack()
		imageIDs = map[string]struct{}{}
		layerID = strings.ReplaceAll(settings.Buildpack.ID, "/", "_")
	})

	it.After(func() {
		for id := range imageIDs {
			Expect(docker.Image.Remove.Execute(id)).To(Succeed())
		}

		Expect(docker.Volume.Remove.Execute(occam.CacheVolumeNames(name))).To(Succeed())
		Expect(os.RemoveAll(source)).To(Succeed())
	})

	context("when BP_NODE_EXCLUDE_BUNDLED_NPM is not set", func() {
		it("keeps the bundled npm in the node layer", func() {
			image, logs := build("npm_launch_app", nil)

			Expect(logs).NotTo(ContainSubstring("bundled npm"))
			Expect(exists(image, fmt.Sprintf("/layers/%s/node/lib/node_modules/npm", layerID))).To(BeTrue())
			Expect(exists(image, fmt.Sprintf("/layers/%s/npm", layerID))).To(BeFalse())
		})
	})

	context("when BP_NODE_EXCLUDE_BUNDLED_NPM=true", func() {
		context("and npm is required at launch", func() {
			it("moves the bundled npm to the npm layer", func() {
				image, logs := build("npm_launch_app", map[string]string{"BP_NODE_EXCLUDE_BUNDLED_NPM": "true"})

				Expect(logs).To(ContainLines(
					MatchRegexp(fmt.Sprintf(`    Moving bundled npm to layer /layers/%s/npm \(build: false, launch: true\)`, layerID)),
				))
				Expect(exists(image, fmt.Sprintf("/layers/%s/node/lib/node_modules/npm", layerID))).To(BeFalse())
				Expect(exists(image, fmt.Sprintf("/layers/%s/node/bin/npm", layerID))).To(BeFalse())
				Expect(exists(image, fmt.Sprintf("/layers/%s/npm/lib/node_modules/npm/package.json", layerID))).To(BeTrue())
				Expect(exists(image, fmt.Sprintf("/layers/%s/npm/bin/npm", layerID))).To(BeTrue())
			})
		})

		context("and npm is required at launch but BP_NPM_VERSION is set", func() {
			it("does not put the bundled npm in the image", func() {
				image, _ := build("npm_launch_app", map[string]string{
					"BP_NODE_EXCLUDE_BUNDLED_NPM": "true",
					"BP_NPM_VERSION":              "11",
				})

				Expect(exists(image, fmt.Sprintf("/layers/%s/node/lib/node_modules/npm", layerID))).To(BeFalse())
				Expect(exists(image, fmt.Sprintf("/layers/%s/npm", layerID))).To(BeFalse())
			})
		})

		context("and npm is not required", func() {
			it("removes the bundled npm", func() {
				image, logs := build("simple_app", map[string]string{"BP_NODE_EXCLUDE_BUNDLED_NPM": "true"})

				Expect(logs).To(ContainLines(
					"    Removing bundled npm, not required at build or launch",
				))
				Expect(exists(image, fmt.Sprintf("/layers/%s/node/lib/node_modules/npm", layerID))).To(BeFalse())
				Expect(exists(image, fmt.Sprintf("/layers/%s/npm", layerID))).To(BeFalse())
			})
		})

		context("and the app is rebuilt with the variable turned off", func() {
			it("does not reuse the earlier layers", func() {
				first, _ := build("npm_launch_app", map[string]string{"BP_NODE_EXCLUDE_BUNDLED_NPM": "true"})
				Expect(exists(first, fmt.Sprintf("/layers/%s/node/lib/node_modules/npm", layerID))).To(BeFalse())

				second, logs := build("npm_launch_app", nil)
				Expect(logs).NotTo(ContainSubstring("Reusing cached layer"))
				Expect(exists(second, fmt.Sprintf("/layers/%s/node/lib/node_modules/npm", layerID))).To(BeTrue())
				Expect(exists(second, fmt.Sprintf("/layers/%s/npm", layerID))).To(BeFalse())
			})
		})
	})
}
