# From a volume: its contents at the moment of the call become the image.
resource "dtcloud_image" "golden" {
  name             = "golden-debian-12"
  source_volume_id = dtcloud_volume.golden.id
  disk_format      = "qcow2"
  os_distro        = "debian12"
  min_disk         = 10
  visibility       = "private"
}

# From a snapshot: the platform chooses the format itself.
resource "dtcloud_image" "nightly" {
  name               = "nightly-data"
  source_snapshot_id = dtcloud_snapshot.nightly.id
  os_distro          = "debian12"
}
