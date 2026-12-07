package vrmx

import "math"

// Vec2 is a 2D float32 vector.
type Vec2 struct {
	X, Y float32
}

func (v Vec2) Add(o Vec2) Vec2      { return Vec2{v.X + o.X, v.Y + o.Y} }
func (v Vec2) Sub(o Vec2) Vec2      { return Vec2{v.X - o.X, v.Y - o.Y} }
func (v Vec2) Scale(s float32) Vec2 { return Vec2{v.X * s, v.Y * s} }
func (v Vec2) Dot(o Vec2) float32   { return v.X*o.X + v.Y*o.Y }
func (v Vec2) LenSq() float32       { return v.X*v.X + v.Y*v.Y }
func (v Vec2) Len() float32         { return float32(math.Sqrt(float64(v.LenSq()))) }
func (v Vec2) Array() [2]float32    { return [2]float32{v.X, v.Y} }

func (v Vec2) Normalize() Vec2 {
	l := v.Len()
	if l < 1e-8 {
		return Vec2{}
	}
	inv := 1 / l
	return Vec2{v.X * inv, v.Y * inv}
}

func (v Vec2) Lerp(o Vec2, t float32) Vec2 {
	return Vec2{
		v.X + (o.X-v.X)*t,
		v.Y + (o.Y-v.Y)*t,
	}
}

// Vec3 is a 3D float32 vector.
type Vec3 struct {
	X, Y, Z float32
}

func (v Vec3) Add(o Vec3) Vec3      { return Vec3{v.X + o.X, v.Y + o.Y, v.Z + o.Z} }
func (v Vec3) Sub(o Vec3) Vec3      { return Vec3{v.X - o.X, v.Y - o.Y, v.Z - o.Z} }
func (v Vec3) Scale(s float32) Vec3 { return Vec3{v.X * s, v.Y * s, v.Z * s} }
func (v Vec3) Neg() Vec3            { return Vec3{-v.X, -v.Y, -v.Z} }
func (v Vec3) Dot(o Vec3) float32   { return v.X*o.X + v.Y*o.Y + v.Z*o.Z }
func (v Vec3) LenSq() float32       { return v.X*v.X + v.Y*v.Y + v.Z*v.Z }
func (v Vec3) Len() float32         { return float32(math.Sqrt(float64(v.LenSq()))) }
func (v Vec3) Dist(o Vec3) float32  { return v.Sub(o).Len() }
func (v Vec3) Array() [3]float32    { return [3]float32{v.X, v.Y, v.Z} }

func (v Vec3) Cross(o Vec3) Vec3 {
	return Vec3{
		v.Y*o.Z - v.Z*o.Y,
		v.Z*o.X - v.X*o.Z,
		v.X*o.Y - v.Y*o.X,
	}
}

func (v Vec3) Normalize() Vec3 {
	l := v.Len()
	if l < 1e-8 {
		return Vec3{}
	}
	inv := 1 / l
	return Vec3{v.X * inv, v.Y * inv, v.Z * inv}
}

func (v Vec3) Lerp(o Vec3, t float32) Vec3 {
	return Vec3{
		v.X + (o.X-v.X)*t,
		v.Y + (o.Y-v.Y)*t,
		v.Z + (o.Z-v.Z)*t,
	}
}

func (v Vec3) Min(o Vec3) Vec3 {
	return Vec3{min32(v.X, o.X), min32(v.Y, o.Y), min32(v.Z, o.Z)}
}

func (v Vec3) Max(o Vec3) Vec3 {
	return Vec3{max32(v.X, o.X), max32(v.Y, o.Y), max32(v.Z, o.Z)}
}

// Vec4 is a 4D float32 vector.
type Vec4 struct {
	X, Y, Z, W float32
}

func (v Vec4) Add(o Vec4) Vec4      { return Vec4{v.X + o.X, v.Y + o.Y, v.Z + o.Z, v.W + o.W} }
func (v Vec4) Sub(o Vec4) Vec4      { return Vec4{v.X - o.X, v.Y - o.Y, v.Z - o.Z, v.W - o.W} }
func (v Vec4) Scale(s float32) Vec4 { return Vec4{v.X * s, v.Y * s, v.Z * s, v.W * s} }
func (v Vec4) Dot(o Vec4) float32   { return v.X*o.X + v.Y*o.Y + v.Z*o.Z + v.W*o.W }
func (v Vec4) LenSq() float32       { return v.Dot(v) }
func (v Vec4) Len() float32         { return float32(math.Sqrt(float64(v.LenSq()))) }
func (v Vec4) XYZ() Vec3            { return Vec3{v.X, v.Y, v.Z} }
func (v Vec4) Array() [4]float32    { return [4]float32{v.X, v.Y, v.Z, v.W} }

func (v Vec4) Normalize() Vec4 {
	l := v.Len()
	if l < 1e-8 {
		return Vec4{}
	}
	inv := 1 / l
	return Vec4{v.X * inv, v.Y * inv, v.Z * inv, v.W * inv}
}

func (v Vec4) Lerp(o Vec4, t float32) Vec4 {
	return Vec4{
		v.X + (o.X-v.X)*t,
		v.Y + (o.Y-v.Y)*t,
		v.Z + (o.Z-v.Z)*t,
		v.W + (o.W-v.W)*t,
	}
}

// Quat is a unit quaternion (X, Y, Z imaginary; W scalar).
type Quat struct {
	X, Y, Z, W float32
}

// QuatIdentity returns the identity quaternion.
func QuatIdentity() Quat {
	return Quat{0, 0, 0, 1}
}

func (q Quat) Dot(o Quat) float32 {
	return q.X*o.X + q.Y*o.Y + q.Z*o.Z + q.W*o.W
}

func (q Quat) LenSq() float32 {
	return q.X*q.X + q.Y*q.Y + q.Z*q.Z + q.W*q.W
}

func (q Quat) Len() float32 {
	return float32(math.Sqrt(float64(q.LenSq())))
}

func (q Quat) Normalize() Quat {
	l := q.Len()
	if l < 1e-8 {
		return QuatIdentity()
	}
	inv := 1 / l
	return Quat{q.X * inv, q.Y * inv, q.Z * inv, q.W * inv}
}

func (q Quat) Conjugate() Quat {
	return Quat{-q.X, -q.Y, -q.Z, q.W}
}

func (q Quat) Inverse() Quat {
	lsq := q.LenSq()
	if lsq < 1e-8 {
		return QuatIdentity()
	}
	inv := 1 / lsq
	return Quat{-q.X * inv, -q.Y * inv, -q.Z * inv, q.W * inv}
}

// Mul returns the Hamilton product q * o.
func (q Quat) Mul(o Quat) Quat {
	return Quat{
		X: q.W*o.X + q.X*o.W + q.Y*o.Z - q.Z*o.Y,
		Y: q.W*o.Y - q.X*o.Z + q.Y*o.W + q.Z*o.X,
		Z: q.W*o.Z + q.X*o.Y - q.Y*o.X + q.Z*o.W,
		W: q.W*o.W - q.X*o.X - q.Y*o.Y - q.Z*o.Z,
	}
}

// RotateVec3 rotates v by unit quaternion q.
func (q Quat) RotateVec3(v Vec3) Vec3 {
	// t = 2 * cross(q.xyz, v)
	tx := 2 * (q.Y*v.Z - q.Z*v.Y)
	ty := 2 * (q.Z*v.X - q.X*v.Z)
	tz := 2 * (q.X*v.Y - q.Y*v.X)
	// v' = v + q.w * t + cross(q.xyz, t)
	return Vec3{
		X: v.X + q.W*tx + (q.Y*tz - q.Z*ty),
		Y: v.Y + q.W*ty + (q.Z*tx - q.X*tz),
		Z: v.Z + q.W*tz + (q.X*ty - q.Y*tx),
	}
}

// Slerp performs spherical linear interpolation from q to o by t in [0, 1].
func (q Quat) Slerp(o Quat, t float32) Quat {
	dot := q.Dot(o)
	if dot < 0 {
		dot = -dot
		o = Quat{-o.X, -o.Y, -o.Z, -o.W}
	}
	if dot > 0.9995 {
		return Quat{
			X: q.X + (o.X-q.X)*t,
			Y: q.Y + (o.Y-q.Y)*t,
			Z: q.Z + (o.Z-q.Z)*t,
			W: q.W + (o.W-q.W)*t,
		}.Normalize()
	}
	if dot > 1 {
		dot = 1
	}
	theta0 := math.Acos(float64(dot))
	theta := theta0 * float64(t)
	sinTheta0 := math.Sin(theta0)
	s1 := float32(math.Sin(theta) / sinTheta0)
	s0 := float32(math.Cos(theta)) - dot*s1
	return Quat{
		X: s0*q.X + s1*o.X,
		Y: s0*q.Y + s1*o.Y,
		Z: s0*q.Z + s1*o.Z,
		W: s0*q.W + s1*o.W,
	}.Normalize()
}

// QuatFromAxisAngle creates a unit quaternion rotating by angleRad radians around axis.
func QuatFromAxisAngle(axis Vec3, angleRad float32) Quat {
	n := axis.Normalize()
	if n.LenSq() < 1e-8 {
		return QuatIdentity()
	}
	half := float64(angleRad) * 0.5
	s := float32(math.Sin(half))
	c := float32(math.Cos(half))
	return Quat{n.X * s, n.Y * s, n.Z * s, c}
}

// QuatFromEuler creates a unit quaternion from Euler angles (in radians)
// applied in intrinsic Y-X-Z order (yaw around Y, pitch around X, roll around Z),
// i.e. Q = Qy(y) * Qx(x) * Qz(z).
func QuatFromEuler(x, y, z float32) Quat {
	hx := float64(x) * 0.5
	hy := float64(y) * 0.5
	hz := float64(z) * 0.5
	cx, sx := float32(math.Cos(hx)), float32(math.Sin(hx))
	cy, sy := float32(math.Cos(hy)), float32(math.Sin(hy))
	cz, sz := float32(math.Cos(hz)), float32(math.Sin(hz))
	return Quat{
		X: cy*sx*cz + sy*cx*sz,
		Y: sy*cx*cz - cy*sx*sz,
		Z: cy*cx*sz - sy*sx*cz,
		W: cy*cx*cz + sy*sx*sz,
	}
}

// QuatFromUnitVectors returns the shortest-arc quaternion rotating unit vector from to unit vector to.
func QuatFromUnitVectors(from, to Vec3) Quat {
	f := from.Normalize()
	t := to.Normalize()
	if f.LenSq() < 1e-8 || t.LenSq() < 1e-8 {
		return QuatIdentity()
	}
	dot := f.Dot(t)
	if dot >= 0.999999 {
		return QuatIdentity()
	}
	if dot <= -0.999999 {
		axis := Vec3{1, 0, 0}.Cross(f)
		if axis.LenSq() < 1e-6 {
			axis = Vec3{0, 1, 0}.Cross(f)
		}
		return QuatFromAxisAngle(axis.Normalize(), math.Pi)
	}
	c := f.Cross(t)
	return Quat{c.X, c.Y, c.Z, 1 + dot}.Normalize()
}

// QuatLookRotation builds a right-handed rotation quaternion whose +Z axis points along forward
// and +Y axis aligns as closely as possible with up.
func QuatLookRotation(forward, up Vec3) Quat {
	z := forward.Normalize()
	if z.LenSq() < 1e-8 {
		return QuatIdentity()
	}
	u := up.Normalize()
	if u.LenSq() < 1e-8 {
		u = Vec3{0, 1, 0}
	}
	x := u.Cross(z)
	if x.LenSq() < 1e-8 {
		// forward is parallel to up; choose fallback up
		alt := Vec3{0, 0, 1}
		if math.Abs(float64(z.Z)) > 0.9 {
			alt = Vec3{1, 0, 0}
		}
		x = alt.Cross(z)
	}
	x = x.Normalize()
	y := z.Cross(x)
	// Rotation matrix with columns x, y, z
	m := Mat4{
		x.X, x.Y, x.Z, 0,
		y.X, y.Y, y.Z, 0,
		z.X, z.Y, z.Z, 0,
		0, 0, 0, 1,
	}
	return QuatFromMat4(m)
}

// QuatFromMat4 extracts a unit quaternion from the upper-left 3x3 rotation part of m.
// Assumes the upper-left 3x3 is orthonormal (no scale/shear).
func QuatFromMat4(m Mat4) Quat {
	// Column-major: m[col*4 + row]
	m00, m10, m20 := m[0], m[1], m[2]
	m01, m11, m21 := m[4], m[5], m[6]
	m02, m12, m22 := m[8], m[9], m[10]

	trace := m00 + m11 + m22
	var q Quat
	if trace > 0 {
		s := float32(math.Sqrt(float64(trace+1.0))) * 2
		q.W = 0.25 * s
		q.X = (m21 - m12) / s
		q.Y = (m02 - m20) / s
		q.Z = (m10 - m01) / s
	} else if m00 > m11 && m00 > m22 {
		s := float32(math.Sqrt(float64(1.0+m00-m11-m22))) * 2
		q.W = (m21 - m12) / s
		q.X = 0.25 * s
		q.Y = (m01 + m10) / s
		q.Z = (m02 + m20) / s
	} else if m11 > m22 {
		s := float32(math.Sqrt(float64(1.0+m11-m00-m22))) * 2
		q.W = (m02 - m20) / s
		q.X = (m01 + m10) / s
		q.Y = 0.25 * s
		q.Z = (m12 + m21) / s
	} else {
		s := float32(math.Sqrt(float64(1.0+m22-m00-m11))) * 2
		q.W = (m10 - m01) / s
		q.X = (m02 + m20) / s
		q.Y = (m12 + m21) / s
		q.Z = 0.25 * s
	}
	return q.Normalize()
}

// Mat4 is a 4x4 float32 matrix stored in column-major order (WGSL/glTF/OpenGL/Metal compatible).
// Element at (row, col) is stored at index col*4 + row.
type Mat4 [16]float32

// Mat4Identity returns the 4x4 identity matrix.
func Mat4Identity() Mat4 {
	return Mat4{
		1, 0, 0, 0,
		0, 1, 0, 0,
		0, 0, 1, 0,
		0, 0, 0, 1,
	}
}

// Mat4TRS constructs a transform matrix T * R * S.
func Mat4TRS(t Vec3, r Quat, s Vec3) Mat4 {
	x, y, z, w := r.X, r.Y, r.Z, r.W
	x2, y2, z2 := x+x, y+y, z+z
	xx, xy, xz := x*x2, x*y2, x*z2
	yy, yz, zz := y*y2, y*z2, z*z2
	wx, wy, wz := w*x2, w*y2, w*z2

	return Mat4{
		(1 - (yy + zz)) * s.X, (xy + wz) * s.X, (xz - wy) * s.X, 0,
		(xy - wz) * s.Y, (1 - (xx + zz)) * s.Y, (yz + wx) * s.Y, 0,
		(xz + wy) * s.Z, (yz - wx) * s.Z, (1 - (xx + yy)) * s.Z, 0,
		t.X, t.Y, t.Z, 1,
	}
}

// Mat4Mul multiplies two column-major 4x4 matrices (a * b).
func Mat4Mul(a, b Mat4) Mat4 {
	var out Mat4
	for c := 0; c < 4; c++ {
		bc0 := b[c*4+0]
		bc1 := b[c*4+1]
		bc2 := b[c*4+2]
		bc3 := b[c*4+3]
		out[c*4+0] = a[0]*bc0 + a[4]*bc1 + a[8]*bc2 + a[12]*bc3
		out[c*4+1] = a[1]*bc0 + a[5]*bc1 + a[9]*bc2 + a[13]*bc3
		out[c*4+2] = a[2]*bc0 + a[6]*bc1 + a[10]*bc2 + a[14]*bc3
		out[c*4+3] = a[3]*bc0 + a[7]*bc1 + a[11]*bc2 + a[15]*bc3
	}
	return out
}

// Mat4Invert computes the inverse of m. Returns (Mat4Identity(), false) if singular.
func Mat4Invert(m Mat4) (Mat4, bool) {
	a00, a01, a02, a03 := float64(m[0]), float64(m[1]), float64(m[2]), float64(m[3])
	a10, a11, a12, a13 := float64(m[4]), float64(m[5]), float64(m[6]), float64(m[7])
	a20, a21, a22, a23 := float64(m[8]), float64(m[9]), float64(m[10]), float64(m[11])
	a30, a31, a32, a33 := float64(m[12]), float64(m[13]), float64(m[14]), float64(m[15])

	b00 := a00*a11 - a01*a10
	b01 := a00*a12 - a02*a10
	b02 := a00*a13 - a03*a10
	b03 := a01*a12 - a02*a11
	b04 := a01*a13 - a03*a11
	b05 := a02*a13 - a03*a12
	b06 := a20*a31 - a21*a30
	b07 := a20*a32 - a22*a30
	b08 := a20*a33 - a23*a30
	b09 := a21*a32 - a22*a31
	b10 := a21*a33 - a23*a31
	b11 := a22*a33 - a23*a32

	det := b00*b11 - b01*b10 + b02*b09 + b03*b08 - b04*b07 + b05*b06
	c0 := math.Sqrt(a00*a00 + a01*a01 + a02*a02 + a03*a03)
	c1 := math.Sqrt(a10*a10 + a11*a11 + a12*a12 + a13*a13)
	c2 := math.Sqrt(a20*a20 + a21*a21 + a22*a22 + a23*a23)
	c3 := math.Sqrt(a30*a30 + a31*a31 + a32*a32 + a33*a33)
	eps := c0 * c1 * c2 * c3 * 1e-12
	if eps < 1e-30 {
		eps = 1e-30
	}
	if math.IsNaN(det) || math.IsInf(det, 0) || math.Abs(det) < eps {
		return Mat4Identity(), false
	}
	invDet := 1.0 / det

	return Mat4{
		float32((a11*b11 - a12*b10 + a13*b09) * invDet),
		float32((a02*b10 - a01*b11 - a03*b09) * invDet),
		float32((a31*b05 - a32*b04 + a33*b03) * invDet),
		float32((a22*b04 - a21*b05 - a23*b03) * invDet),

		float32((a12*b08 - a10*b11 - a13*b07) * invDet),
		float32((a00*b11 - a02*b08 + a03*b07) * invDet),
		float32((a32*b02 - a30*b05 - a33*b01) * invDet),
		float32((a20*b05 - a22*b02 + a23*b01) * invDet),

		float32((a10*b10 - a11*b08 + a13*b06) * invDet),
		float32((a01*b08 - a00*b10 - a03*b06) * invDet),
		float32((a30*b04 - a31*b02 + a33*b00) * invDet),
		float32((a21*b02 - a20*b04 - a23*b00) * invDet),

		float32((a11*b07 - a10*b09 - a12*b06) * invDet),
		float32((a00*b09 - a01*b07 + a02*b06) * invDet),
		float32((a31*b01 - a30*b03 - a32*b00) * invDet),
		float32((a20*b03 - a21*b01 + a22*b00) * invDet),
	}, true
}

// inverseTranspose3x3 computes the inverse-transpose of the upper-left 3x3 of m
// (stored in the upper-left 3x3 of the returned Mat4), properly preserving normals
// under rotation and non-uniform scaling.
func inverseTranspose3x3(m Mat4) Mat4 {
	// Upper-left 3x3 columns: a_{row}{col}
	a00, a10, a20 := float64(m[0]), float64(m[1]), float64(m[2])
	a01, a11, a21 := float64(m[4]), float64(m[5]), float64(m[6])
	a02, a12, a22 := float64(m[8]), float64(m[9]), float64(m[10])

	// Cofactors C_{row}{col}
	c00 := a11*a22 - a12*a21
	c01 := -(a10*a22 - a12*a20)
	c02 := a10*a21 - a11*a20

	c10 := -(a01*a22 - a02*a21)
	c11 := a00*a22 - a02*a20
	c12 := -(a00*a21 - a01*a20)

	c20 := a01*a12 - a02*a11
	c21 := -(a00*a12 - a02*a10)
	c22 := a00*a11 - a01*a10

	det := a00*c00 + a01*c01 + a02*c02
	n0 := math.Sqrt(a00*a00 + a10*a10 + a20*a20)
	n1 := math.Sqrt(a01*a01 + a11*a11 + a21*a21)
	n2 := math.Sqrt(a02*a02 + a12*a12 + a22*a22)
	eps := n0 * n1 * n2 * 1e-12
	if eps < 1e-30 {
		eps = 1e-30
	}
	if math.IsNaN(det) || math.IsInf(det, 0) || math.Abs(det) < eps {
		return m
	}
	invDet := 1.0 / det
	// (M^-1)^T = C / det, stored in column-major order: column j holds (C_0j, C_1j, C_2j).
	return Mat4{
		float32(c00 * invDet), float32(c10 * invDet), float32(c20 * invDet), 0,
		float32(c01 * invDet), float32(c11 * invDet), float32(c21 * invDet), 0,
		float32(c02 * invDet), float32(c12 * invDet), float32(c22 * invDet), 0,
		0, 0, 0, 1,
	}
}

// Mat4Perspective creates a right-handed perspective projection matrix looking down -Z
// with clip-space Z in [0, 1] (WGSL, Metal, DirectX compatible).
func Mat4Perspective(fovYRad, aspect, near, far float32) Mat4 {
	f := float32(1.0 / math.Tan(float64(fovYRad)*0.5))
	nf := 1.0 / (near - far)
	return Mat4{
		f / aspect, 0, 0, 0,
		0, f, 0, 0,
		0, 0, far * nf, -1,
		0, 0, far * near * nf, 0,
	}
}

// Mat4LookAt creates a right-handed view matrix with camera at eye looking at target.
func Mat4LookAt(eye, target, up Vec3) Mat4 {
	z := eye.Sub(target).Normalize()
	if z.LenSq() < 1e-8 {
		z = Vec3{0, 0, 1}
	}
	x := up.Cross(z).Normalize()
	if x.LenSq() < 1e-8 {
		alt := Vec3{1, 0, 0}
		if math.Abs(float64(z.X)) > 0.9 {
			alt = Vec3{0, 0, 1}
		}
		x = alt.Cross(z).Normalize()
	}
	y := z.Cross(x)
	return Mat4{
		x.X, y.X, z.X, 0,
		x.Y, y.Y, z.Y, 0,
		x.Z, y.Z, z.Z, 0,
		-x.Dot(eye), -y.Dot(eye), -z.Dot(eye), 1,
	}
}

// Mat4TransformPoint transforms a 3D point by affine/projective matrix m (with w=1).
func Mat4TransformPoint(m Mat4, p Vec3) Vec3 {
	return Vec3{
		X: m[0]*p.X + m[4]*p.Y + m[8]*p.Z + m[12],
		Y: m[1]*p.X + m[5]*p.Y + m[9]*p.Z + m[13],
		Z: m[2]*p.X + m[6]*p.Y + m[10]*p.Z + m[14],
	}
}

// Mat4TransformDir transforms a 3D direction vector by the upper-left 3x3 of m (w=0).
func Mat4TransformDir(m Mat4, d Vec3) Vec3 {
	return Vec3{
		X: m[0]*d.X + m[4]*d.Y + m[8]*d.Z,
		Y: m[1]*d.X + m[5]*d.Y + m[9]*d.Z,
		Z: m[2]*d.X + m[6]*d.Y + m[10]*d.Z,
	}
}

// Mat4Translation extracts the translation column from m.
func Mat4Translation(m Mat4) Vec3 {
	return Vec3{m[12], m[13], m[14]}
}

// Mat4Decompose decomposes an affine transform matrix into translation, rotation, and scale.
func Mat4Decompose(m Mat4) (t Vec3, r Quat, s Vec3) {
	t = Vec3{m[12], m[13], m[14]}
	c0 := Vec3{m[0], m[1], m[2]}
	c1 := Vec3{m[4], m[5], m[6]}
	c2 := Vec3{m[8], m[9], m[10]}
	sx := c0.Len()
	sy := c1.Len()
	sz := c2.Len()

	// Check determinant sign for reflection.
	det := m[0]*(m[5]*m[10]-m[6]*m[9]) - m[4]*(m[1]*m[10]-m[2]*m[9]) + m[8]*(m[1]*m[6]-m[2]*m[5])
	if det < 0 {
		sx = -sx
	}
	s = Vec3{sx, sy, sz}

	var rot Mat4
	if math.Abs(float64(sx)) > 1e-8 {
		inv := 1 / sx
		rot[0], rot[1], rot[2] = m[0]*inv, m[1]*inv, m[2]*inv
	} else {
		rot[0] = 1
	}
	if math.Abs(float64(sy)) > 1e-8 {
		inv := 1 / sy
		rot[4], rot[5], rot[6] = m[4]*inv, m[5]*inv, m[6]*inv
	} else {
		rot[5] = 1
	}
	if math.Abs(float64(sz)) > 1e-8 {
		inv := 1 / sz
		rot[8], rot[9], rot[10] = m[8]*inv, m[9]*inv, m[10]*inv
	} else {
		rot[10] = 1
	}
	rot[15] = 1
	r = QuatFromMat4(rot)
	return t, r, s
}

// AABB is an axis-aligned bounding box.
type AABB struct {
	Min Vec3
	Max Vec3
}

// EmptyAABB returns an inverted AABB ready to be expanded with points.
func EmptyAABB() AABB {
	inf := float32(math.Inf(1))
	ninf := float32(math.Inf(-1))
	return AABB{
		Min: Vec3{inf, inf, inf},
		Max: Vec3{ninf, ninf, ninf},
	}
}

// Valid reports whether the AABB contains at least one point.
func (b AABB) Valid() bool {
	return b.Min.X <= b.Max.X && b.Min.Y <= b.Max.Y && b.Min.Z <= b.Max.Z
}

// Expand grows the AABB to include p.
func (b *AABB) Expand(p Vec3) {
	if p.X < b.Min.X {
		b.Min.X = p.X
	}
	if p.Y < b.Min.Y {
		b.Min.Y = p.Y
	}
	if p.Z < b.Min.Z {
		b.Min.Z = p.Z
	}
	if p.X > b.Max.X {
		b.Max.X = p.X
	}
	if p.Y > b.Max.Y {
		b.Max.Y = p.Y
	}
	if p.Z > b.Max.Z {
		b.Max.Z = p.Z
	}
}

// ExpandAABB grows the AABB to include o if o is valid.
func (b *AABB) ExpandAABB(o AABB) {
	if !o.Valid() {
		return
	}
	b.Expand(o.Min)
	b.Expand(o.Max)
}

// Center returns the midpoint of the AABB.
func (b AABB) Center() Vec3 {
	if !b.Valid() {
		return Vec3{}
	}
	return b.Min.Add(b.Max).Scale(0.5)
}

// Size returns the extents (Max - Min) of the AABB.
func (b AABB) Size() Vec3 {
	if !b.Valid() {
		return Vec3{}
	}
	return b.Max.Sub(b.Min)
}

func clamp32(v, lo, hi float32) float32 {
	if v < lo {
		return lo
	}
	if v > hi {
		return hi
	}
	return v
}

func min32(a, b float32) float32 {
	if a < b {
		return a
	}
	return b
}

func max32(a, b float32) float32 {
	if a > b {
		return a
	}
	return b
}

func lerp32(a, b, t float32) float32 {
	return a + (b-a)*t
}

// SRGBToLinear converts an sRGB color component to linear light using the
// piecewise IEC 61966-2-1 EOTF. Values > 1 (HDR) are extrapolated smoothly.
func SRGBToLinear(c float32) float32 {
	if c <= 0 {
		return 0
	}
	v := float64(c)
	if v <= 0.04045 {
		return float32(v / 12.92)
	}
	return float32(math.Pow((v+0.055)/1.055, 2.4))
}

// LinearToSRGB converts a linear-light color component to sRGB using the
// piecewise IEC 61966-2-1 OETF.
func LinearToSRGB(c float32) float32 {
	if c <= 0 {
		return 0
	}
	v := float64(c)
	if v <= 0.0031308 {
		return float32(v * 12.92)
	}
	return float32(1.055*math.Pow(v, 1.0/2.4) - 0.055)
}
