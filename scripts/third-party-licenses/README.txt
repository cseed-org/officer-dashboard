Third-party software in this image: where its licence text and its source are.
LICENSE and NOTICE are the dashboard's own.

In /app/dashboard and /app/dashboard-backup
  go/LICENSE                    Go standard library   https://go.dev/dl/
  go/<module>@<version>/        Go modules            https://proxy.golang.org/<module>/@v/<version>.zip
  glibc/                        GNU C Library, statically linked, LGPL-2.1
                                Debian source package glibc @GLIBC@
                                https://snapshot.debian.org/package/glibc/@GLIBC@/
                                To relink with another glibc, build server/Dockerfile of
                                https://github.com/cseed-org/officer-dashboard
  libgcc/                       GCC 12 runtime library, statically linked, GPL-3 with the GCC Runtime
                                Library Exception   https://packages.debian.org/source/bookworm/gcc-12
  npm/<name>@<version>/         npm packages          https://www.npmjs.com/package/<name>/v/<version>
  fonts/, link-icons/           fonts and icons; each list names its sources

In /bin, from the Docker official image busybox:stable-musl
  busybox/                      BusyBox @BUSYBOX@, GPL-2.0
                                https://busybox.net/downloads/busybox-@BUSYBOX@.tar.bz2
  musl/                         musl, statically linked   https://musl.libc.org/releases/
  getconf/                      getconf, from main/musl of https://gitlab.alpinelinux.org/alpine/aports
                                Patches, configuration and exact addresses: Dockerfile.builder and
                                .patches of https://github.com/docker-library/busybox

In /etc/ssl/certs
  ca-certificates/              Mozilla's CA certificates, MPL-2.0
                                https://packages.debian.org/source/bookworm/ca-certificates
