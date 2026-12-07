// Package vrmx implements a pure-Go, renderer-independent VRM 0.x and VRM 1.0
// avatar runtime on top of GLB / glTF 2.0.
//
// It parses binary .vrm / .glb files, normalizes VRM 0.x (-Z forward) models to
// VRM 1.0 (+Z forward), and evaluates humanoid normalized bone poses,
// expressions (blend shapes with override rules), eye LookAt tracking, node
// constraints, SpringBone Verlet physics with sphere and capsule colliders,
// MToon material parameters, VRMA animation retargeting, and zero-allocation
// per-frame morph-target and skeletal skinning into sorted DrawCalls.
package vrmx
