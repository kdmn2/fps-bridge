// Package scenario holds end-to-end checks of whole device setups against a fake server: the
// library is read, every game is synced the way the window does it, the settings are read back
// from disk and every package must then be ready to play with a working launch command.
// scripts/check.sh runs them (with the rest of the tests) before every build.
package scenario
