// Package version is Hermes' version, the one place it is set: build.ps1
// names the Windows zip after it and android/build.sh gives it to the apps
// (versionName, and versionCode = major*10000 + minor*100 + patch).
package version

const Version = "1.0.0"
