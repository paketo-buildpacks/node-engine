package nodeengine_test

import (
	"bytes"
	"os"
	"path/filepath"
	"testing"

	nodeengine "github.com/paketo-buildpacks/node-engine/v5"
	"github.com/paketo-buildpacks/node-engine/v5/fakes"
	"github.com/paketo-buildpacks/packit/v2"
	"github.com/paketo-buildpacks/packit/v2/chronos"
	"github.com/paketo-buildpacks/packit/v2/postal"
	"github.com/paketo-buildpacks/packit/v2/sbom"
	"github.com/paketo-buildpacks/packit/v2/scribe"
	"github.com/sclevine/spec"
	"github.com/sclevine/spec/report"

	. "github.com/onsi/gomega"
)

// Own entry point so that upstream's init_test.go does not need an overlay.
func TestUnitBundledNpm(t *testing.T) {
	suite := spec.New("bundled-npm", spec.Report(report.Terminal{}))
	suite("NpmLayerTypes", testNpmLayerTypes)
	suite("IsNpmLayerReusable", testIsNpmLayerReusable)
	suite("MoveBundledNpm", testMoveBundledNpm)
	suite("BuildWithExcludedNpm", testBuildWithExcludedNpm)
	suite.Run(t)
}

// writeFakeNode creates the parts of a Node.js distribution that matter here.
func writeFakeNode(layerPath string) error {
	for _, dir := range []string{"bin", "lib/node_modules/npm/bin", "lib/node_modules/corepack"} {
		if err := os.MkdirAll(filepath.Join(layerPath, dir), 0o755); err != nil {
			return err
		}
	}
	if err := os.WriteFile(filepath.Join(layerPath, "bin", "node"), []byte("node"), 0o755); err != nil {
		return err
	}
	for _, f := range []string{"npm-cli.js", "npx-cli.js"} {
		if err := os.WriteFile(filepath.Join(layerPath, "lib/node_modules/npm/bin", f), []byte("cli"), 0o755); err != nil {
			return err
		}
	}
	if err := os.Symlink("../lib/node_modules/npm/bin/npm-cli.js", filepath.Join(layerPath, "bin", "npm")); err != nil {
		return err
	}
	return os.Symlink("../lib/node_modules/npm/bin/npx-cli.js", filepath.Join(layerPath, "bin", "npx"))
}

func testNpmLayerTypes(t *testing.T, context spec.G, it spec.S) {
	Expect := NewWithT(t).Expect

	it("is build-only when npm is not required at launch", func() {
		build, launch := nodeengine.NpmLayerTypes(true, true, false, false)
		Expect(build).To(BeTrue())
		Expect(launch).To(BeFalse())
	})

	it("is launch when npm is required at launch and BP_NPM_VERSION is not set", func() {
		_, launch := nodeengine.NpmLayerTypes(true, true, true, false)
		Expect(launch).To(BeTrue())
	})

	it("is not launch when BP_NPM_VERSION provides npm", func() {
		_, launch := nodeengine.NpmLayerTypes(true, true, true, true)
		Expect(launch).To(BeFalse())
	})

	it("is neither when nothing needs node or npm at build or launch", func() {
		build, launch := nodeengine.NpmLayerTypes(false, false, false, false)
		Expect(build).To(BeFalse())
		Expect(launch).To(BeFalse())
	})
}

func testIsNpmLayerReusable(t *testing.T, context spec.G, it spec.S) {
	Expect := NewWithT(t).Expect

	it("is not reusable when the exclusion setting changed", func() {
		node := packit.Layer{Metadata: map[string]interface{}{nodeengine.ExcludeBundledNpmKey: true}}
		Expect(nodeengine.IsNpmLayerReusable(node, packit.Layer{}, "sha", false, false, false)).To(BeFalse())
		Expect(nodeengine.IsNpmLayerReusable(packit.Layer{}, packit.Layer{}, "sha", true, true, false)).To(BeFalse())
	})

	it("is reusable when the exclusion is off on both builds", func() {
		Expect(nodeengine.IsNpmLayerReusable(packit.Layer{}, packit.Layer{}, "sha", false, false, false)).To(BeTrue())
	})

	it("compares the npm layer checksum and flags", func() {
		node := packit.Layer{Metadata: map[string]interface{}{nodeengine.ExcludeBundledNpmKey: true}}
		npm := packit.Layer{Metadata: map[string]interface{}{
			nodeengine.DepKey: "sha", nodeengine.BuildKey: true, nodeengine.LaunchKey: false,
		}}
		Expect(nodeengine.IsNpmLayerReusable(node, npm, "sha", true, true, false)).To(BeTrue())
		Expect(nodeengine.IsNpmLayerReusable(node, npm, "other", true, true, false)).To(BeFalse())
		Expect(nodeengine.IsNpmLayerReusable(node, npm, "sha", true, true, true)).To(BeFalse())
	})
}

func testMoveBundledNpm(t *testing.T, context spec.G, it spec.S) {
	var (
		Expect          = NewWithT(t).Expect
		nodeDir, npmDir string
	)

	it.Before(func() {
		var err error
		nodeDir, err = os.MkdirTemp("", "node")
		Expect(err).NotTo(HaveOccurred())
		npmDir, err = os.MkdirTemp("", "npm")
		Expect(err).NotTo(HaveOccurred())
		Expect(writeFakeNode(nodeDir)).To(Succeed())
	})

	it.After(func() {
		Expect(os.RemoveAll(nodeDir)).To(Succeed())
		Expect(os.RemoveAll(npmDir)).To(Succeed())
	})

	it("moves npm and its links, leaving node and corepack", func() {
		Expect(nodeengine.MoveBundledNpm(nodeDir, npmDir)).To(Succeed())

		Expect(filepath.Join(nodeDir, "lib/node_modules/npm")).NotTo(BeAnExistingFile())
		Expect(filepath.Join(nodeDir, "bin/npm")).NotTo(BeAnExistingFile())
		Expect(filepath.Join(nodeDir, "bin/npx")).NotTo(BeAnExistingFile())
		Expect(filepath.Join(nodeDir, "bin/node")).To(BeAnExistingFile())
		Expect(filepath.Join(nodeDir, "lib/node_modules/corepack")).To(BeADirectory())

		// The relative links resolve inside the npm layer.
		Expect(filepath.Join(npmDir, "bin/npm")).To(BeAnExistingFile())
		Expect(filepath.Join(npmDir, "bin/npx")).To(BeAnExistingFile())

		for _, dir := range []string{"bin", "lib", "lib/node_modules", "lib/node_modules/npm"} {
			info, err := os.Stat(filepath.Join(npmDir, dir))
			Expect(err).NotTo(HaveOccurred())
			Expect(info.Mode().Perm()).To(Equal(os.FileMode(0o755)), dir)
		}
	})

	it("does nothing when the distribution has no npm", func() {
		Expect(os.RemoveAll(filepath.Join(nodeDir, "lib/node_modules/npm"))).To(Succeed())
		Expect(nodeengine.MoveBundledNpm(nodeDir, npmDir)).To(Succeed())
	})

	it("removes npm when nothing needs it", func() {
		Expect(nodeengine.RemoveBundledNpm(nodeDir)).To(Succeed())
		Expect(filepath.Join(nodeDir, "lib/node_modules/npm")).NotTo(BeAnExistingFile())
		Expect(filepath.Join(nodeDir, "bin/npm")).NotTo(BeAnExistingFile())
		Expect(filepath.Join(nodeDir, "bin/node")).To(BeAnExistingFile())
	})
}

func testBuildWithExcludedNpm(t *testing.T, context spec.G, it spec.S) {
	var (
		Expect = NewWithT(t).Expect

		layersDir, cnbDir string
		entryResolver     *fakes.EntryResolver
		dependencyManager *fakes.DependencyManager
		npmLaunchRequired bool
		build             packit.BuildFunc
		buildContext      packit.BuildContext
	)

	it.Before(func() {
		var err error
		layersDir, err = os.MkdirTemp("", "layers")
		Expect(err).NotTo(HaveOccurred())
		cnbDir, err = os.MkdirTemp("", "cnb")
		Expect(err).NotTo(HaveOccurred())

		t.Setenv(nodeengine.ExcludeBundledNpmEnv, "true")
		npmLaunchRequired = false

		entryResolver = &fakes.EntryResolver{}
		entryResolver.ResolveCall.Returns.BuildpackPlanEntry = packit.BuildpackPlanEntry{
			Name:     "node",
			Metadata: map[string]interface{}{"version": "24"},
		}
		entryResolver.MergeLayerTypesCall.Stub = func(name string, _ []packit.BuildpackPlanEntry) (bool, bool) {
			if name == "npm" {
				return npmLaunchRequired, true
			}
			return true, true // node: launch and build
		}

		dependencyManager = &fakes.DependencyManager{}
		dependencyManager.ResolveCall.Returns.Dependency = postal.Dependency{Name: "Node Engine", Version: "24.22.3", Checksum: "sha256:abc"}
		dependencyManager.DeliverCall.Stub = func(_ postal.Dependency, _, layerPath, _ string) error {
			return writeFakeNode(layerPath)
		}

		sbomGenerator := &fakes.SBOMGenerator{}
		sbomGenerator.GenerateFromDependencyCall.Returns.SBOM = sbom.SBOM{}

		build = nodeengine.Build(entryResolver, dependencyManager, sbomGenerator, scribe.NewEmitter(bytes.NewBuffer(nil)), chronos.DefaultClock)
		buildContext = packit.BuildContext{
			CNBPath:       cnbDir,
			Stack:         "some-stack",
			BuildpackInfo: packit.BuildpackInfo{Name: "Some Buildpack", Version: "1.2.3", SBOMFormats: []string{sbom.CycloneDXFormat}},
			Plan:          packit.BuildpackPlan{Entries: []packit.BuildpackPlanEntry{{Name: "node", Metadata: map[string]interface{}{"version": "24"}}}},
			Platform:      packit.Platform{Path: "platform"},
			Layers:        packit.Layers{Path: layersDir},
		}
	})

	it.After(func() {
		Expect(os.RemoveAll(layersDir)).To(Succeed())
		Expect(os.RemoveAll(cnbDir)).To(Succeed())
	})

	it("puts npm in a build-only layer", func() {
		result, err := build(buildContext)
		Expect(err).NotTo(HaveOccurred())
		Expect(result.Layers).To(HaveLen(2))

		node, npm := result.Layers[0], result.Layers[1]
		Expect(node.Name).To(Equal("node"))
		Expect(node.Launch).To(BeTrue())
		Expect(node.Metadata[nodeengine.ExcludeBundledNpmKey]).To(Equal(true))
		Expect(filepath.Join(node.Path, "lib/node_modules/npm")).NotTo(BeAnExistingFile())

		Expect(npm.Name).To(Equal("npm"))
		Expect(npm.Build).To(BeTrue())
		Expect(npm.Cache).To(BeTrue())
		Expect(npm.Launch).To(BeFalse())
		Expect(filepath.Join(npm.Path, "bin/npm")).To(BeAnExistingFile())
	})

	it("keeps npm at launch when it is required at launch", func() {
		npmLaunchRequired = true
		result, err := build(buildContext)
		Expect(err).NotTo(HaveOccurred())
		Expect(result.Layers[1].Launch).To(BeTrue())
	})

	it("does not keep npm at launch when BP_NPM_VERSION is set", func() {
		npmLaunchRequired = true
		t.Setenv("BP_NPM_VERSION", "11")
		result, err := build(buildContext)
		Expect(err).NotTo(HaveOccurred())
		Expect(result.Layers[1].Launch).To(BeFalse())
	})

	it("reinstalls node when the flag is turned off after a cached build", func() {
		result, err := build(buildContext)
		Expect(err).NotTo(HaveOccurred())
		// Simulate the cached metadata of the previous build.
		Expect(os.WriteFile(filepath.Join(layersDir, "node.toml"),
			[]byte("[metadata]\n  dependency-sha = \"sha256:abc\"\n  build = true\n  launch = true\n  exclude-bundled-npm = true\n"), 0o644)).To(Succeed())
		Expect(result.Layers).To(HaveLen(2))

		t.Setenv(nodeengine.ExcludeBundledNpmEnv, "false")
		result, err = build(buildContext)
		Expect(err).NotTo(HaveOccurred())

		Expect(dependencyManager.DeliverCall.CallCount).To(Equal(2))
		node := result.Layers[0]
		Expect(filepath.Join(node.Path, "lib/node_modules/npm")).To(BeADirectory())
		Expect(filepath.Join(node.Path, "bin/npm")).To(BeAnExistingFile())
		// The stale npm layer is cleared and not used.
		Expect(result.Layers).To(HaveLen(2))
		Expect(result.Layers[1].Build || result.Layers[1].Launch || result.Layers[1].Cache).To(BeFalse())
	})

	it("reuses both layers on a cached rebuild", func() {
		_, err := build(buildContext)
		Expect(err).NotTo(HaveOccurred())
		Expect(os.WriteFile(filepath.Join(layersDir, "node.toml"),
			[]byte("[metadata]\n  dependency-sha = \"sha256:abc\"\n  build = true\n  launch = true\n  exclude-bundled-npm = true\n"), 0o644)).To(Succeed())
		Expect(os.WriteFile(filepath.Join(layersDir, "npm.toml"),
			[]byte("[metadata]\n  dependency-sha = \"sha256:abc\"\n  build = true\n  launch = false\n"), 0o644)).To(Succeed())

		result, err := build(buildContext)
		Expect(err).NotTo(HaveOccurred())
		Expect(dependencyManager.DeliverCall.CallCount).To(Equal(1))
		Expect(result.Layers).To(HaveLen(2))
		Expect(result.Layers[1].Build).To(BeTrue())
	})

	it("fails on an invalid flag value", func() {
		t.Setenv(nodeengine.ExcludeBundledNpmEnv, "maybe")
		_, err := build(buildContext)
		Expect(err).To(MatchError(ContainSubstring("failed to parse BP_NODE_EXCLUDE_BUNDLED_NPM")))
	})
}
