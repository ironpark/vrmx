package ggvrm

import (
	"sync"

	"github.com/ironpark/ggfx"
)

const mtoonWGSL = `
struct Uniforms {
	u_mvp:            mat4x4f,
	u_view:           mat4x4f,
	u_camera_pos:     vec4f, // xyz: eye, w: aspect
	u_light_dir:      vec4f,
	u_light_color:    vec4f,
	u_ambient_color:  vec4f,
	u_base_color:     vec4f,
	u_shade_color:    vec4f,
	u_shading_params: vec4f, // x: shift, y: toony, z: uvMaskWrapS, w: uvMaskWrapT
	u_matcap_color:   vec4f,
	u_rim_color:      vec4f, // rgb: parametricRimColor, w: rimLightingMix
	u_rim_params:     vec4f, // x: fresnelPower, y: lift, z: 0, w: 0
	u_emissive_color: vec4f,
	u_outline_color:  vec4f,
	u_outline_params: vec4f, // x: mode (0=none, 1=world, 2=screen), y: width, z: lightingMix, w: 0
	u_alpha_params:   vec4f, // x: alphaMode, y: alphaCutoff, z: 0, w: 0
	u_uv_transform:   vec4f, // xy: scale, zw: offset
	u_aux_flags:      vec4f, // x: hasNormalTex, y: hasShadingShiftTex, z: hasRimMultiplyTex, w: hasUVAnimMaskTex
	u_aux_atlas:      vec4f, // x: auxAtlasActive, y: hasEmissiveTex, z: auxTileSize, w: mirroredFlag
	u_aux_params:     vec4f, // x: normalScale, y: shadingShiftTexScale, z: giEqualization, w: unlitFlag
	u_uv_anim:        vec4f, // x: scrollPhaseX, y: scrollPhaseY, z: rotPhaseRad, w: uvAnimActive
	u_wrap_color:     vec4f, // x: baseWrapS, y: baseWrapT, z: shadeWrapS, w: shadeWrapT
	u_wrap_detail:    vec4f, // x: emissiveWrapS, y: emissiveWrapT, z: normalWrapS, w: normalWrapT
	u_wrap_aux:       vec4f, // x: shiftWrapS, y: shiftWrapT, z: rimWrapS, w: rimWrapT
}
@group(1) @binding(0) var<uniform> u: Uniforms;

fn safe_normalize(v: vec3f) -> vec3f {
	let l = length(v);
	if (l > 1e-6) {
		return v / l;
	}
	return vec3f(0.0, 1.0, 0.0);
}

// Exact piecewise IEC 61966-2-1 sRGB transfer functions.
fn srgb_to_linear(c: vec3f) -> vec3f {
	let x = max(c, vec3f(0.0));
	let lo = x / 12.92;
	let hi = pow((x + vec3f(0.055)) / 1.055, vec3f(2.4));
	return select(hi, lo, x <= vec3f(0.04045));
}

fn linear_to_srgb(c: vec3f) -> vec3f {
	let x = clamp(c, vec3f(0.0), vec3f(1.0));
	let lo = x * 12.92;
	let hi = vec3f(1.055) * pow(max(x, vec3f(1e-7)), vec3f(1.0 / 2.4)) - vec3f(0.055);
	return select(hi, lo, x <= vec3f(0.0031308));
}

// glTF 2.0 sampler wrap mode encoding: 0 = REPEAT, 1 = CLAMP_TO_EDGE, 2 = MIRRORED_REPEAT.
fn wrap_axis(x: f32, mode: f32) -> f32 {
	if (mode > 1.5) {
		let t = x - 2.0 * floor(x * 0.5);
		return 1.0 - abs(t - 1.0);
	}
	if (mode > 0.5) {
		return clamp(x, 0.0, 1.0);
	}
	return x - floor(x);
}

fn wrap_uv(uv: vec2f, modes: vec2f) -> vec2f {
	return vec2f(wrap_axis(uv.x, modes.x), wrap_axis(uv.y, modes.y));
}

fn sample_src0_wrapped(uv: vec2f, modes: vec2f) -> vec4f {
	if (modes.x < 0.5 && modes.y < 0.5) {
		return sample_src0(uv);
	}
	return sample_src0_clamp(wrap_uv(uv, modes));
}

fn sample_src1_wrapped(uv: vec2f, modes: vec2f) -> vec4f {
	if (modes.x < 0.5 && modes.y < 0.5) {
		return sample_src1(uv);
	}
	return sample_src1_clamp(wrap_uv(uv, modes));
}

fn sample_src3_wrapped(uv: vec2f, modes: vec2f) -> vec4f {
	if (modes.x < 0.5 && modes.y < 0.5) {
		return sample_src3(uv);
	}
	return sample_src3_clamp(wrap_uv(uv, modes));
}

fn sample_aux(uv: vec2f, quad_x: f32, quad_y: f32, modes: vec2f) -> vec4f {
	let wrapped = wrap_uv(uv, modes);
	let tile_size = max(u.u_aux_atlas.z, 2.0);
	let eps = 0.55 / tile_size;
	let local_uv = clamp(wrapped, vec2f(eps), vec2f(1.0 - eps));
	let tile_uv = (vec2f(quad_x, quad_y) + local_uv) * 0.5;
	return sample_src3_clamp(tile_uv);
}

fn perturb_normal(n: vec3f, dp1: vec3f, dp2: vec3f, duv1: vec2f, duv2: vec2f, map_n: vec3f) -> vec3f {
	let det = duv1.x * duv2.y - duv1.y * duv2.x;
	if (abs(det) <= 1e-10) {
		return n;
	}
	let inv_det = 1.0 / det;
	let raw_t = (duv2.y * dp1 - duv1.y * dp2) * inv_det;
	let raw_b = (-duv2.x * dp1 + duv1.x * dp2) * inv_det;
	let t_orth = raw_t - n * dot(n, raw_t);
	let t_len = length(t_orth);
	if (t_len <= 1e-6) {
		return n;
	}
	let t_norm = t_orth / t_len;
	let b_orth = raw_b - n * dot(n, raw_b) - t_norm * dot(t_norm, raw_b);
	let b_len = length(b_orth);
	if (b_len <= 1e-6) {
		return n;
	}
	let b_norm = b_orth / b_len;
	return safe_normalize(t_norm * map_n.x + b_norm * map_n.y + n * map_n.z);
}

fn vertex(v: Vertex3D) -> VertexOut3D {
	let raw_norm_len = length(v.normal);
	let norm = safe_normalize(v.normal);
	var pos = v.position;
	var clip: vec4f;

	// Per-vertex outline mask is encoded in normal length; tiny floor (1e-3) preserves
	// lighting normal direction when mask == 0 while snapping extrusion mask to 0.0.
	let mask = select(raw_norm_len, 0.0, raw_norm_len < 0.005);
	let outline_w = u.u_outline_params.y * mask;
	if (u.u_outline_params.x > 0.5 && u.u_outline_params.x < 1.5) {
		// World-space inverted-hull outline extrusion.
		pos = pos + norm * outline_w;
		clip = u.u_mvp * vec4f(pos, 1.0);
	} else if (u.u_outline_params.x >= 1.5) {
		// Screen-space inverted-hull outline extrusion (NDC height = 2.0).
		clip = u.u_mvp * vec4f(pos, 1.0);
		let clip_n = (u.u_mvp * vec4f(norm, 0.0)).xy;
		let aspect = max(u.u_camera_pos.w, 0.001);
		let screen_n = vec2f(clip_n.x * aspect, clip_n.y);
		let sn_len = length(screen_n);
		if (sn_len > 1e-6) {
			let dir = screen_n / sn_len;
			clip.x = clip.x + (dir.x / aspect) * (2.0 * outline_w * clip.w);
			clip.y = clip.y + dir.y * (2.0 * outline_w * clip.w);
		}
	} else {
		clip = u.u_mvp * vec4f(pos, 1.0);
	}

	let uv = v.uv * u.u_uv_transform.xy + u.u_uv_transform.zw;
	return VertexOut3D(
		clip,
		pos,
		norm,
		uv,
		v.color,
		vec4f(0.0),
	);
}

fn fragment(v: Fragment3D) -> vec4f {
	let aux_active = u.u_aux_atlas.x > 0.5 && src3_has_texture();

	// MToon UV animation (rotation around (0.5, 0.5) matching three-vrm + scroll, optionally masked by B channel).
	var anim_uv = v.uv;
	if (u.u_uv_anim.w > 0.5) {
		var uv_mask = 1.0;
		if (u.u_aux_flags.w > 0.5 && aux_active) {
			uv_mask = sample_aux(v.uv, 0.0, 1.0, u.u_shading_params.zw).b;
		}
		let angle = u.u_uv_anim.z * uv_mask;
		let c = cos(angle);
		let s = sin(angle);
		let centered = v.uv - vec2f(0.5, 0.5);
		let rotated = vec2f(
			centered.x * c + centered.y * s,
			-centered.x * s + centered.y * c,
		) + vec2f(0.5, 0.5);
		anim_uv = rotated + u.u_uv_anim.xy * uv_mask;
	}

	// Screen-space derivatives for tangent-frame normal mapping (computed before discard).
	let dp1 = dpdx(v.world_pos);
	let dp2 = dpdy(v.world_pos);
	let duv1 = dpdx(anim_uv);
	let duv2 = dpdy(anim_uv);

	var base_rgb = u.u_base_color.rgb * v.color.rgb;
	var alpha = u.u_base_color.a * v.color.a;

	if (src0_has_texture()) {
		let tex0 = sample_src0_wrapped(anim_uv, u.u_wrap_color.xy);
		base_rgb = base_rgb * srgb_to_linear(tex0.rgb);
		alpha = alpha * tex0.a;
	}

	alpha = clamp(alpha, 0.0, 1.0);
	let alpha_mode = u.u_alpha_params.x;
	if (alpha_mode > 0.5 && alpha_mode < 1.5) {
		// AlphaMask cutoff.
		if (alpha < u.u_alpha_params.y) {
			discard;
		}
		alpha = 1.0;
	} else if (alpha_mode <= 0.5) {
		// AlphaOpaque forces solid alpha.
		alpha = 1.0;
	}

	var col: vec3f;
	if (u.u_aux_params.w > 0.5) {
		// KHR_materials_unlit / VRM Unlit: output base color directly without lighting or emissive.
		col = base_rgb;
	} else {
		var n = safe_normalize(v.world_norm);
		// Flip normal only on non-outline backfaces (respecting mirrored winding).
		let is_backface = select(!front_facing(), front_facing(), u.u_aux_atlas.w > 0.5);
		if (u.u_outline_params.x < 0.5 && is_backface) {
			n = -n;
		}

		// Tangent-space normal map perturbation (aux atlas quadrant (1,0)).
		if (u.u_aux_flags.x > 0.5 && aux_active) {
			let raw_n = sample_aux(anim_uv, 1.0, 0.0, u.u_wrap_detail.zw).rgb * 2.0 - vec3f(1.0);
			let map_n = vec3f(raw_n.xy * u.u_aux_params.x, raw_n.z);
			n = perturb_normal(n, dp1, dp2, duv1, duv2, map_n);
		}

		// MToon 1.0 linearstep cel shading in linear color space.
		let light_dir = safe_normalize(u.u_light_dir.xyz);
		let ndotl = dot(n, light_dir);
		var shift = u.u_shading_params.x;
		if (u.u_aux_flags.y > 0.5 && aux_active) {
			shift = shift + sample_aux(anim_uv, 0.0, 1.0, u.u_wrap_aux.xy).r * u.u_aux_params.y;
		}
		let toony = clamp(u.u_shading_params.y, 0.0, 1.0);
		let feather = max(1.0 - toony, 0.5e-4);
		let shading = clamp((ndotl + shift + feather) / max(2.0 * feather, 1e-4), 0.0, 1.0);

		var shade_rgb = u.u_shade_color.rgb * v.color.rgb;
		if (src1_has_texture()) {
			let tex1 = sample_src1_wrapped(anim_uv, u.u_wrap_color.zw);
			shade_rgb = shade_rgb * srgb_to_linear(tex1.rgb);
		}

		// Direct toon shading + GI-equalized ambient illumination per VRMC_materials_mtoon-1.0.
		let gi_eq = clamp(u.u_aux_params.z, 0.0, 1.0);
		let direct_col = mix(shade_rgb, base_rgb, shading) * u.u_light_color.rgb;
		let hemi = clamp(n.y * 0.5 + 0.5, 0.0, 1.0);
		let raw_gi = u.u_ambient_color.rgb * mix(0.6, 1.4, hemi);
		let gi = mix(raw_gi, u.u_ambient_color.rgb, gi_eq);
		col = direct_col + base_rgb * gi;

		// Combined MatCap + Parametric Fresnel rim lighting modulated by RimMultiplyTexture and rimLightingMix.
		var rim = vec3f(0.0);
		if (src2_has_texture()) {
			let view_n = safe_normalize((u.u_view * vec4f(n, 0.0)).xyz);
			let matcap_uv = vec2f(view_n.x * 0.5 + 0.5, 0.5 - view_n.y * 0.5);
			let mc = sample_src2_clamp(matcap_uv);
			rim = rim + srgb_to_linear(mc.rgb) * u.u_matcap_color.rgb;
		}
		let view_dir = safe_normalize(u.u_camera_pos.xyz - v.world_pos);
		let ndotv = max(dot(n, view_dir), 0.0);
		let rim_base = clamp(1.0 - ndotv + u.u_rim_params.y, 0.0, 1.0);
		let rim_pow = max(u.u_rim_params.x, 0.001);
		let rim_factor = pow(rim_base, rim_pow);
		rim = rim + u.u_rim_color.rgb * rim_factor;
		if (u.u_aux_flags.z > 0.5 && aux_active) {
			rim = rim * srgb_to_linear(sample_aux(anim_uv, 1.0, 1.0, u.u_wrap_aux.zw).rgb);
		}
		let rim_mix = clamp(u.u_rim_color.w, 0.0, 1.0);
		let lighting_col = u.u_light_color.rgb * shading + gi;
		col = col + rim * mix(vec3f(1.0), lighting_col, rim_mix);

		// Emissive contribution (from aux atlas quadrant (0,0) or direct src3).
		var emissive = u.u_emissive_color.rgb;
		if (u.u_aux_atlas.y > 0.5 && src3_has_texture()) {
			if (aux_active) {
				emissive = emissive * srgb_to_linear(sample_aux(anim_uv, 0.0, 0.0, u.u_wrap_detail.xy).rgb);
			} else {
				let tex3 = sample_src3_wrapped(anim_uv, u.u_wrap_detail.xy);
				emissive = emissive * srgb_to_linear(tex3.rgb);
			}
		}
		col = col + emissive;
	}

	// Inverted-hull outline tinting.
	if (u.u_outline_params.x > 0.5) {
		let outline_mix = clamp(u.u_outline_params.z, 0.0, 1.0);
		col = u.u_outline_color.rgb * mix(vec3f(1.0), col, outline_mix);
	}

	let final_rgb = linear_to_srgb(col);
	return vec4f(final_rgb * alpha, alpha);
}
`

var mtoonShader = sync.OnceValues(func() (*ggfx.Shader, error) {
	return ggfx.NewShader3D([]byte(mtoonWGSL))
})
