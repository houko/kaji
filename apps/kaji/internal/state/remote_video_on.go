//go:build !js && !android

package state

// remoteVideoViewer says whether this build can show a remote desktop's video; the Android and web apps show its JPEG frames.
const remoteVideoViewer = true
