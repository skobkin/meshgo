//go:build no_selfupdate

package app

// ManagedBuild marks builds which a package manager installs and updates. By
// the project's convention these are the ones without self-update.
const ManagedBuild = true
