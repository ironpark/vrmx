package vrmx

import (
	"image"
)

// SpecVersion identifies which VRM (or plain glTF) specification a loaded model uses.
type SpecVersion int

const (
	SpecGLTF SpecVersion = iota
	SpecVRM0
	SpecVRM1
)

func (s SpecVersion) String() string {
	switch s {
	case SpecVRM0:
		return "VRM 0.x"
	case SpecVRM1:
		return "VRM 1.0"
	default:
		return "glTF 2.0"
	}
}

// Meta holds unified model metadata across VRM 0.x, VRM 1.0, and plain glTF.
type Meta struct {
	SpecVersion               SpecVersion
	Name                      string
	Version                   string
	Authors                   []string
	CopyrightInformation      string
	ContactInformation        string
	References                []string
	ThirdPartyLicenses        string
	Thumbnail                 *image.NRGBA
	LicenseName               string
	LicenseURL                string
	OtherPermissionURL        string
	AvatarPermission          string
	AllowExcessivelyViolent   bool
	AllowExcessivelySexual    bool
	CommercialUsage           string
	AllowPoliticalOrReligious bool
	AllowAntisocialOrHate     bool
	CreditNotation            string
	AllowRedistribution       bool
	Modification              string
	OtherLicenseURL           string
}

// VRM 1.0 VRMC_vrm.meta schema
type vrm1MetaJSON struct {
	Name                           string   `json:"name"`
	Version                        string   `json:"version"`
	Authors                        []string `json:"authors"`
	CopyrightInformation           string   `json:"copyrightInformation"`
	ContactInformation             string   `json:"contactInformation"`
	References                     []string `json:"references"`
	ThirdPartyLicenses             string   `json:"thirdPartyLicenses"`
	ThumbnailImage                 *int     `json:"thumbnailImage"`
	LicenseURL                     string   `json:"licenseUrl"`
	AvatarPermission               string   `json:"avatarPermission"`
	AllowExcessivelyViolentUsage   bool     `json:"allowExcessivelyViolentUsage"`
	AllowExcessivelySexualUsage    bool     `json:"allowExcessivelySexualUsage"`
	CommercialUsage                string   `json:"commercialUsage"`
	AllowPoliticalOrReligiousUsage bool     `json:"allowPoliticalOrReligiousUsage"`
	AllowAntisocialOrHateUsage     bool     `json:"allowAntisocialOrHateUsage"`
	CreditNotation                 string   `json:"creditNotation"`
	AllowRedistribution            bool     `json:"allowRedistribution"`
	Modification                   string   `json:"modification"`
	OtherLicenseURL                string   `json:"otherLicenseUrl"`
}

// VRM 0.x VRM.meta schema
type vrm0MetaJSON struct {
	Title              string `json:"title"`
	Version            string `json:"version"`
	Author             string `json:"author"`
	ContactInformation string `json:"contactInformation"`
	Reference          string `json:"reference"`
	Texture            *int   `json:"texture"`
	AllowedUserName    string `json:"allowedUserName"`
	ViolentUssageName  string `json:"violentUssageName"` // sic: VRM 0.x spec typo
	SexualUssageName   string `json:"sexualUssageName"`  // sic: VRM 0.x spec typo
	CommercialUssage   string `json:"commercialUssageName"`
	OtherPermissionURL string `json:"otherPermissionUrl"`
	LicenseName        string `json:"licenseName"`
	OtherLicenseURL    string `json:"otherLicenseUrl"`
}

func parseVRM1Meta(raw *vrm1MetaJSON, doc *glbDocument, textures []*Texture) Meta {
	m := Meta{SpecVersion: SpecVRM1}
	if raw == nil {
		return m
	}
	m.Name = raw.Name
	m.Version = raw.Version
	if len(raw.Authors) > 0 {
		m.Authors = append([]string(nil), raw.Authors...)
	}
	m.CopyrightInformation = raw.CopyrightInformation
	m.ContactInformation = raw.ContactInformation
	if len(raw.References) > 0 {
		m.References = append([]string(nil), raw.References...)
	}
	m.ThirdPartyLicenses = raw.ThirdPartyLicenses
	m.LicenseURL = raw.LicenseURL
	m.AvatarPermission = raw.AvatarPermission
	m.AllowExcessivelyViolent = raw.AllowExcessivelyViolentUsage
	m.AllowExcessivelySexual = raw.AllowExcessivelySexualUsage
	m.CommercialUsage = raw.CommercialUsage
	m.AllowPoliticalOrReligious = raw.AllowPoliticalOrReligiousUsage
	m.AllowAntisocialOrHate = raw.AllowAntisocialOrHateUsage
	m.CreditNotation = raw.CreditNotation
	m.AllowRedistribution = raw.AllowRedistribution
	m.Modification = raw.Modification
	m.OtherLicenseURL = raw.OtherLicenseURL

	if raw.ThumbnailImage != nil && *raw.ThumbnailImage >= 0 && *raw.ThumbnailImage < len(doc.root.Images) {
		imgIdx := *raw.ThumbnailImage
		for ti, texDef := range doc.root.Textures {
			if ti < len(textures) && textures[ti] != nil && textures[ti].Image != nil &&
				texDef.Source != nil && *texDef.Source == imgIdx {
				m.Thumbnail = textures[ti].Image
				break
			}
		}
		if m.Thumbnail == nil {
			if img, err := doc.decodeImage(imgIdx); err == nil {
				m.Thumbnail = img
			}
		}
	}
	return m
}

func parseVRM0Meta(raw *vrm0MetaJSON, textures []*Texture) Meta {
	m := Meta{SpecVersion: SpecVRM0}
	if raw == nil {
		return m
	}
	m.Name = raw.Title
	m.Version = raw.Version
	if raw.Author != "" {
		m.Authors = []string{raw.Author}
	}
	m.ContactInformation = raw.ContactInformation
	if raw.Reference != "" {
		m.References = []string{raw.Reference}
	}
	m.LicenseName = raw.LicenseName
	m.OtherPermissionURL = raw.OtherPermissionURL
	m.OtherLicenseURL = raw.OtherLicenseURL
	if raw.OtherLicenseURL != "" {
		m.LicenseURL = raw.OtherLicenseURL
	}
	m.AvatarPermission = raw.AllowedUserName
	m.AllowExcessivelyViolent = raw.ViolentUssageName == "Allow"
	m.AllowExcessivelySexual = raw.SexualUssageName == "Allow"
	m.CommercialUsage = raw.CommercialUssage

	if raw.Texture != nil && *raw.Texture >= 0 && *raw.Texture < len(textures) && textures[*raw.Texture] != nil {
		m.Thumbnail = textures[*raw.Texture].Image
	}
	return m
}
