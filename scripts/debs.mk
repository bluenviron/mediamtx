define DOCKERFILE_DEBS
FROM $(BASE_IMAGE)
RUN apk add --no-cache tar make
RUN go install github.com/goreleaser/nfpm/v2/cmd/nfpm@v2.43.0
WORKDIR /s
COPY Makefile ./Makefile
COPY scripts ./scripts
COPY binaries ./binaries
RUN make debs-nodocker
endef
export DOCKERFILE_DEBS

define DEBS_SCRIPT
VERSION="$$(basename binaries/mediamtx_*_linux_amd64.tar.gz | sed 's/^mediamtx_\(.*\)_linux_amd64\.tar\.gz$$/\1/')"
export DEB_VERSION="$$(echo "$${VERSION#v}" | sed 's/-/~/')"

mkdir -p debs

build_deb() {
    tarball_arch="$$1"
    export DEB_ARCH="$$2"

    rm -rf tmp-deb
    mkdir tmp-deb
    tar -C tmp-deb -xzf "binaries/mediamtx_$${VERSION}_linux_$${tarball_arch}.tar.gz"

    awk '
        /^authInternalUsers:/ {
            print "authInternalUsers: []"
            skip_users = 1
            next
        }
        skip_users && /^[^[:space:]]/ {
            print ""
            skip_users = 0
        }
        !skip_users
    ' tmp-deb/mediamtx.yml > tmp-deb/mediamtx.yml.new
    mv tmp-deb/mediamtx.yml.new tmp-deb/mediamtx.yml

    awk '
        /^@@MEDIAAMTX_ASC@@$$/ {
            while ((getline keyline < "scripts/deb-packaging/mediamtx.asc") > 0)
                print keyline
            next
        }
        { print }
    ' scripts/deb-packaging/postinst > tmp-deb/postinst

    nfpm package -p deb -f scripts/deb-packaging/nfpm.yaml -t debs/

    rm -rf tmp-deb
}

build_deb amd64 amd64
build_deb arm64 arm64
build_deb armv7 armhf
endef
export DEBS_SCRIPT

debs-nodocker:
	@sh -eu -c "$$DEBS_SCRIPT"

debs:
	echo "$$DOCKERFILE_DEBS" | docker build . -f - \
	-t temp-debs
	rm -rf debs && mkdir debs
	docker run --rm -v "$(shell pwd)/debs:/out" \
	temp-debs sh -c "cp /s/debs/*.deb /out/"
	sudo chown -R $(shell id -u):$(shell id -g) debs
