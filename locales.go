package alsoasked

//go:generate go run ./internal/cmd/genlocales

// Language is a search language code, such as [LanguageEn] or [LanguageZhCN].
// Codes are case-sensitive and are the API's codes ("iw", not "he", for
// Hebrew), so use the constants. It is an open enum: a raw code this version
// has no constant for is sent as it is, and the server validates it.
type Language string

// Region is a search region code, such as [RegionUS] or [RegionGB]. Codes are
// case-sensitive ("gb", not "GB"), so use the constants. It is an open enum: a
// raw code this version has no constant for is sent as it is, and the server
// validates it.
type Region string
