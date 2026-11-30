#!/usr/bin/env bash
# shellcheck disable=SC2034
iso_name="archelon"
iso_label="ARCHELON_@LABEL@"
iso_publisher="Archelon <https://github.com/getarchelon/archelon-linux>"
iso_application="Archelon installer"
iso_version="@STAMP@"
install_dir="arch"
buildmodes=('iso')
# Archelon needs UEFI, so only the UEFI boot loader.
bootmodes=('uefi.systemd-boot')
arch="x86_64"
pacman_conf="pacman.conf"
airootfs_image_type="squashfs"
# The package repo is already compressed, so fast zstd rather than xz.
airootfs_image_tool_options=('-comp' 'zstd' '-Xcompression-level' '6' '-b' '1M')
bootstrap_tarball_compression=('zstd' '-c' '-T0' '--auto-threads=logical' '--long' '-19')
file_permissions=(
  ["/etc/shadow"]="0:0:400"
  ["/root"]="0:0:750"
  ["/root/.automated_script.sh"]="0:0:755"
  ["/usr/local/bin/archelon-install"]="0:0:755"
)
