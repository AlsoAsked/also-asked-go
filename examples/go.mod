module github.com/AlsoAsked/also-asked-go/examples

go 1.26.0

require github.com/AlsoAsked/also-asked-go v0.0.0

// The examples build against the SDK in this repository. Framework dependencies (chi, gin, errgroup) belong
// here, never in the SDK's go.mod (plan section 2.17).
replace github.com/AlsoAsked/also-asked-go => ../
