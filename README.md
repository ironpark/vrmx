# vrmx

Pure-Go (`CGO_ENABLED=0`), renderer-independent VRM 0.x / VRM 1.0 avatar runtime inspired by [`pixiv/three-vrm`](https://github.com/pixiv/three-vrm).

## Features

- **GLB / glTF 2.0 binary parser** with strict bounds checking, memory budgets, and fuzz testing (`FuzzLoadBytes`), supporting PNG, JPEG, WebP (`EXT_texture_webp`), `EXT_meshopt_compression` / `KHR_meshopt_compression`, `KHR_texture_basisu` (KTX2), and `KHR_draco_mesh_compression`.
- **Unified VRM 0.x & VRM 1.0 model loader** (`Load`, `LoadFile`, `LoadBytes`) with automatic VRM 0.x → 1.0 coordinate normalization (`-Z` → `+Z`) and plain `.glb` fallback.
- **Humanoid rig**: all 55 standard VRM 1.0 bones, layered pose rotations (manual / animation / idle), hips translation, and T-pose/rest-pose reset.
- **Expression manager**: all 18 standard presets (`happy`, `angry`, `sad`, `relaxed`, `surprised`, `blink`, lip-sync `aa/ih/ou/ee/oh`, gaze) plus custom expressions, MaterialColor/TextureTransform binds, binary snapping, and `overrideBlink` / `overrideLookAt` / `overrideMouth` rules.
- **LookAt & FirstPerson**: bone/expression/UV eye tracking (`LookAt`) and `VRMC_vrm` first-person mesh/triangle visibility filtering (`FirstPerson`).
- **Node constraints**: `VRMC_node_constraint` (`Roll`, `Aim`, `Rotation`) with topological ordering.
- **SpringBone physics**: fixed-substep Verlet integration plus Sphere, Capsule, Plane, and Inside Sphere/Capsule colliders (both VRM 0.x `secondaryAnimation` and VRM 1.0 `VRMC_springBone` / `VRMC_springBone_extended_collider`).
- **MToon materials**: unified `MToonMaterial` parsed from VRM 1.0 `VRMC_materials_mtoon`, VRM 0.x `materialProperties` (with sRGB→Linear migration), and glTF PBR/Unlit fallback.
- **Zero-allocation per-frame evaluation**: morph targets + 4-bone linear blend skinning evaluated into reusable buffers and sorted draw calls (`OPAQUE` → `MASK` → `BLEND+ZWrite` → `BLEND`).
- **VRMA animations & procedural idle**: `LoadAnimationFile` (`VRMC_vrm_animation` including LookAt), `AnimationPlayer` with crossfade, and `IdleController` (auto-blink, breathing, subtle head sway).

## Usage

```go
model, err := vrmx.LoadFile("avatar.vrm")
if err != nil {
	log.Fatal(err)
}
model.SetAutoIdle(true)
model.Expressions.SetValue(vrmx.ExpressionHappy, 0.8)

// In your frame loop:
model.Update(dt)
model.SortTransparent(cameraEyePos)
for _, dc := range model.DrawCalls() {
	// Submit dc.Positions, dc.Normals, dc.UVs, dc.Colors, dc.Indices, dc.Material to your GPU renderer
}
```

## ggui Integration (`github.com/ironpark/vrmx/ggvrm`)

The nested sub-module [`ggvrm`](ggvrm/) provides a GPU-accelerated MToon 3D renderer (using `ggfx` 3D depth passes) and an interactive `ggui.Widget` without adding any GUI dependencies to the root `vrmx` module:

```go
import (
	"github.com/ironpark/ggui"
	"github.com/ironpark/vrmx"
	"github.com/ironpark/vrmx/ggvrm"
)

ggvrm.View(model).
	Size(320, 420).
	BustShot().
	LookAtCursor(true).
	BindExpression(vrmx.ExpressionHappy, happySignal)
```

Run the desktop viewer example:

```bash
cd ggvrm && go run ./examples/viewer [path/to/avatar.vrm]
```

## License

Apache License 2.0
