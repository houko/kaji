//go:build !js && !ios && !android

package state

// remoteVideoViewer says whether this build can show a remote desktop's video; the phone and web apps show its JPEG frames.
const remoteVideoViewer = true
