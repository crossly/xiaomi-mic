#!/usr/bin/env bash
#
# install-virtual-audio.sh — Inspect or install a 2-channel CoreAudio virtual audio
# loopback driver for XiaomiMic on macOS.
#
# Driver background:
#   - MiRemoteV2ch.driver (/Library/Audio/Plug-Ins/HAL/MiRemoteV2ch.driver):
#       Based on BlackHole v0.7.1 with a USB transport patch that overrides
#       kAudioDeviceTransportTypeVirtual ('virt') -> kAudioDeviceTransportTypeUSB ('usb ')
#       so input methods (such as Doubao) recognize it as a standard USB microphone.
#       Uses CoreAudio UID "MiRemoteV2ch_UID" (display name "MiRemoteV 2ch" or "SayAll").
#   - BlackHole2ch.driver (/Library/Audio/Plug-Ins/HAL/BlackHole2ch.driver):
#       Upstream Existential Audio BlackHole 2ch virtual audio driver
#       (CoreAudio UID "BlackHole2ch_UID", display name "BlackHole 2ch").
#
# Usage:
#   ./scripts/install-virtual-audio.sh [--check | --install-blackhole | --help]
#
# Modes:
#   --check               Report installation status of MiRemoteV2ch.driver and
#                         BlackHole2ch.driver without modifying the system.
#                         Exits 0 if at least one driver is present, 1 otherwise.
#   --install-blackhole   Install blackhole-2ch via Homebrew and restart coreaudiod.
#   (no arguments)        Check existing drivers; if none are present and Homebrew
#                         is installed, install blackhole-2ch and restart coreaudiod.

set -euo pipefail

HAL_DIR="/Library/Audio/Plug-Ins/HAL"
MIREMOTE_DRIVER="${HAL_DIR}/MiRemoteV2ch.driver"
BLACKHOLE_DRIVER="${HAL_DIR}/BlackHole2ch.driver"

usage() {
	cat <<'EOF'
Usage: install-virtual-audio.sh [--check | --install-blackhole | --help]

Options:
  --check               Check whether MiRemoteV2ch.driver or BlackHole2ch.driver
                        is installed under /Library/Audio/Plug-Ins/HAL.
  --install-blackhole   Install blackhole-2ch via Homebrew and restart coreaudiod.
  -h, --help            Show this help message.
EOF
}

has_miremote=0
has_blackhole=0

detect_drivers() {
	has_miremote=0
	has_blackhole=0
	if [[ -d "${MIREMOTE_DRIVER}" ]]; then
		has_miremote=1
	fi
	if [[ -d "${BLACKHOLE_DRIVER}" ]]; then
		has_blackhole=1
	fi
}

print_status() {
	echo "CoreAudio HAL Virtual Driver Status (${HAL_DIR}):"
	if [[ "${has_miremote}" -eq 1 ]]; then
		echo "  [installed] MiRemoteV2ch.driver (UID: MiRemoteV2ch_UID, BlackHole v0.7.1 + USB transport patch)"
	else
		echo "  [missing]   MiRemoteV2ch.driver"
	fi
	if [[ "${has_blackhole}" -eq 1 ]]; then
		echo "  [installed] BlackHole2ch.driver (UID: BlackHole2ch_UID)"
	else
		echo "  [missing]   BlackHole2ch.driver"
	fi
}

restart_coreaudiod() {
	echo "Restarting coreaudiod so macOS picks up virtual audio devices..."
	if sudo launchctl kickstart -kp system/com.apple.audio.coreaudiod >/dev/null 2>&1; then
		echo "coreaudiod restarted via launchctl."
	else
		sudo killall -9 coreaudiod
		echo "coreaudiod restarted via killall."
	fi
}

install_blackhole() {
	if ! command -v brew >/dev/null 2>&1; then
		echo "Error: Homebrew (brew) not found. Install Homebrew from https://brew.sh or install BlackHole 2ch manually." >&2
		exit 1
	fi

	if [[ "${has_blackhole}" -eq 1 ]]; then
		echo "BlackHole2ch.driver is already installed at ${BLACKHOLE_DRIVER}."
		return 0
	fi

	echo "Installing blackhole-2ch via Homebrew..."
	brew install blackhole-2ch
	restart_coreaudiod

	detect_drivers
	print_status
	if [[ "${has_blackhole}" -eq 0 ]]; then
		echo "Warning: brew install finished, but ${BLACKHOLE_DRIVER} was not found." >&2
		exit 1
	fi
}

mode="auto"
if [[ $# -gt 1 ]]; then
	usage >&2
	exit 2
fi
if [[ $# -eq 1 ]]; then
	case "$1" in
		--check)
			mode="check"
			;;
		--install-blackhole)
			mode="install"
			;;
		-h|--help)
			usage
			exit 0
			;;
		*)
			echo "Unknown option: $1" >&2
			usage >&2
			exit 2
			;;
	esac
fi

detect_drivers

case "${mode}" in
	check)
		print_status
		if [[ "${has_miremote}" -eq 1 || "${has_blackhole}" -eq 1 ]]; then
			exit 0
		fi
		exit 1
		;;
	install)
		install_blackhole
		;;
	auto)
		print_status
		if [[ "${has_miremote}" -eq 1 || "${has_blackhole}" -eq 1 ]]; then
			echo "A supported 2ch virtual audio driver is already installed."
			exit 0
		fi
		install_blackhole
		;;
esac
