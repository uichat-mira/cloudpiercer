# Device dual-channel release (REL-039)

The shared CI build produces six cloudpiercer-device-* (Classic) and six
cloudpiercer-native-* (Native) artifacts. Keep the two groups in separate
directories. Preserve the original REL-012 filenames inside each group.
No tag, upload or deployment is part of preparation.

1. Take the twelve artifacts from the same successful CI revision on beta or dev. Use
   scripts/prepare-device-release-offline.py plan and candidate separately
   with each flat input and its complete channel store. Use matching tags,
   independent reviewed plan pins and an identical revision. Never reuse
   a published tag. Legacy device-<SHA> releases remain rollback-only.
2. Combine the two verified sets. Use the full SHA of the oldest Server
   confirmed compatible for this candidate. This is a compatibility baseline,
   not a lexicographic version comparison.

        python3 scripts/prepare-device-channels.py --tag "$tag" \
          --classic "$classicStore/$tag" --classic-pin "$classicPin" \
          --native "$nativeStore/$tag" --native-pin "$nativePin" \
          --minimum-server "$serverSHA" --output "$newDirectory"

   The Go toolchain checks platform, source, clean VCS metadata and build
   tags at preparation time. End users do not need it. The resulting directory
   contains twelve unchanged ZIPs with distinct names, matching sidecars and
   channels.json. Record the printed catalog pin independently.
3. Only after release authorization, use the same directory for GitHub
   Releases and the R2 mirror at <mirror>/<tag>/. The historical prod
   device-release workflow is for Classic SHA releases only. Do not use it
   to publish a dual-channel candidate. Verify anonymous downloads from
   both regions before exposing links.

        CP_RELEASE_CATALOG="$newDirectory/channels.json" CP_RELEASE_PIN="$pin" \
          CP_RELEASE_MIRROR="$mirror" go test -v -count=1 -timeout=110m \
          ./internal/devicerelease -run '^TestPublishedDownloads$'

   Omit CP_RELEASE_MIRROR only for a GitHub-only check. It provides no R2
   evidence. Verify the actual files on both sources before enabling a mirror.
4. In a separately reviewed Server change, replace the null catalog in
   internal/webui/assets/channels.json with the verified GitHub catalog and
   set deviceMirror in internal/webui/releases.go only for a verified HTTPS
   base without a trailing slash. Keep null until publication. Reverting to
   null removes both new channels from the site without deleting old assets.
   The /device/channels.json endpoint is a JSON projection, not the canonical
   byte stream for pin verification. Use the GitHub asset for that.

The download page defaults to Classic. The Native Beta link selects
/download?channel=native. The new /device/install.sh and /device/install.ps1
default to Classic. Explicit routes use /device/{classic,native}/install.*
and are generated from the same catalog as the ZIP links. Original /install.*
routes retain the Phase 1 tag selection contract. Installers retry a failed
transfer against the configured mirror only. A wrong digest or REVISION
stops setup. The CLI updater remains REL-040.
