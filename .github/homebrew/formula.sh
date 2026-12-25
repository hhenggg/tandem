#!/bin/sh
# Prints the Homebrew formula for one release.
# Usage: formula.sh v0.1.0 checksums.txt
set -eu

tag=$1
checksums=$2
version=${tag#v}
url=https://github.com/hhenggg/tandem/releases/download/$tag

# sha prints the checksum of the archive for one system, such as linux_arm64.
sha() {
	awk -v file="tandem_${version}_$1.tar.gz" '
		$2 == file { print $1; found = 1 }
		END { if (!found) { print "no checksum for " file > "/dev/stderr"; exit 1 } }
	' "$checksums"
}

# Set one by one, so that a missing checksum stops the script.
darwin_arm64=$(sha darwin_arm64)
darwin_amd64=$(sha darwin_amd64)
linux_arm64=$(sha linux_arm64)
linux_amd64=$(sha linux_amd64)

cat <<FORMULA
# Written by the Homebrew workflow of hhenggg/tandem. Do not edit by hand.
class Tandem < Formula
  desc "Zero-downtime Docker Compose deployments on a single server"
  homepage "https://github.com/hhenggg/tandem"
  version "$version"
  license "Apache-2.0"

  on_macos do
    on_arm do
      url "$url/tandem_${version}_darwin_arm64.tar.gz"
      sha256 "$darwin_arm64"
    end
    on_intel do
      url "$url/tandem_${version}_darwin_amd64.tar.gz"
      sha256 "$darwin_amd64"
    end
  end

  on_linux do
    on_arm do
      url "$url/tandem_${version}_linux_arm64.tar.gz"
      sha256 "$linux_arm64"
    end
    on_intel do
      url "$url/tandem_${version}_linux_amd64.tar.gz"
      sha256 "$linux_amd64"
    end
  end

  def install
    bin.install "tandem"
  end

  test do
    assert_match "tandem version v#{version}", shell_output("#{bin}/tandem --version")
  end
end
FORMULA
