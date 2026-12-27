// Package winble is a small client for Bluetooth LE on Windows, built on WinRT.
// It covers what a connection to a Meshtastic node needs. Every operation can be
// canceled.
//
// Decisions live in files without a build tag, so that they are tested on every
// system. The files with the windows suffix only talk to WinRT.
package winble
