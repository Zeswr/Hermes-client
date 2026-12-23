#!/usr/bin/env bash
# Builds the Hermes TV APK without Gradle: gomobile binds the Go side
# (our code + sing-box's libbox), then the Android SDK tools do the rest:
# aapt2 (resources), javac, d8 (dex), zipalign, apksigner.
#
# Two apps share the Go library and common/ (VPN service, state, icons):
# tv/ (the remote) and phone/ (touch, routing, apps). APP picks one:
#
#   APP=tv android/build.sh     -> build/hermes-tv.apk: debuggable, 32-bit ARM
#                                  only (quick, for the development box)
#   RELEASE=1 APP=tv ...        -> build/Hermes-TV-<version>.apk to hand out:
#                                  not debuggable, 32- and 64-bit ARM
#   RELEASE=1 APP=phone ...     -> build/Hermes-Android-<version>.apk
#   SKIP_GO=1 ...               (reuse build/hermes.aar)
#
# Every build is signed with one key (D:\Android\hermes-release.jks, its
# password in hermes-release.pass next to it; made on the first build).
# Android updates an app only with the same key: keep both files safe,
# outside the repository. Losing them means reinstalling on every box.
#
# Needs: Go, gomobile/gobind v0.1.13 from github.com/sagernet/gomobile,
# the Android SDK (build-tools 36.0.0, platform 36, NDK 28.2) and JDK 17.
set -euo pipefail
cd "$(dirname "$0")"

SDK=${ANDROID_HOME:-/d/Android/Sdk}
SDK=$(cygpath -u "$SDK")
NDK=$SDK/ndk/28.2.13676358
BT=$SDK/build-tools/36.0.0
PLATFORM=$SDK/platforms/android-36/android.jar
JDK=${JDK17:-${JAVA_HOME:-"/c/Program Files/Eclipse Adoptium/jdk-17.0.11.9-hotspot"}}
JDK=$(cygpath -u "$JDK")
KEYSTORE=${KEYSTORE:-/d/Android/hermes-release.jks}
PASSFILE=${KEYSTORE%.jks}.pass
APP=${APP:-tv}
# the version is internal/version's; versionCode grows with it
VERSION_NAME=$(sed -n 's/^const Version = "\(.*\)"$/\1/p' ../internal/version/version.go)
IFS=. read -r V1 V2 V3 <<<"$VERSION_NAME"
VERSION_CODE=$((V1 * 10000 + V2 * 100 + V3))
case $APP in
tv) NAME=TV ;;
phone) NAME=Android ;;
*) echo "APP must be tv or phone" >&2; exit 2 ;;
esac
SINGBOX=1.14.11
TAGS=with_gvisor,with_quic,with_wireguard,with_utls,with_clash_api,http2legacy,badlinkname,tfogo_checklinkname0

export JAVA_HOME=$JDK PATH="$JDK/bin:$PATH"
# The TV build pulls in sing-box's whole module tree, Windows drivers
# (WinDivert) included, which antivirus programs flag as riskware; its Go
# caches stay next to the SDK instead of the user profile.
GOCACHES=${GOCACHES:-/d/Android/go}
export GOMODCACHE="$(cygpath -w "$GOCACHES/mod")" GOCACHE="$(cygpath -w "$GOCACHES/cache")"
OUT=build
mkdir -p $OUT
if [ -n "${RELEASE:-}" ]; then
	TARGETS=android/arm,android/arm64
	DEBUG=
	APK=$OUT/Hermes-$NAME-$VERSION_NAME.apk
else
	TARGETS=${TARGETS:-android/arm}
	DEBUG=--debug-mode
	APK=$OUT/hermes-$APP.apk
fi
w() { cygpath -w "$1"; }

if [ -z "${SKIP_GO:-}" ]; then
	echo "== go (gomobile bind, $TARGETS)"
	(cd go && ANDROID_HOME=$(w "$SDK") ANDROID_NDK_HOME=$(w "$NDK") GOTOOLCHAIN=local \
		gomobile bind -o ../$OUT/hermes.aar -target "$TARGETS" -androidapi 26 -javapkg=app.hermes \
		-trimpath -buildvcs=false -tags "$TAGS" \
		-ldflags "-X github.com/sagernet/sing-box/constant.Version=$SINGBOX -X runtime.godebugDefault=multipathtcp=0,tlssha1=1 -checklinkname=0 -s -w -buildid=" \
		./mobile)
fi

echo "== resources"
rm -rf $OUT/aar $OUT/gen $OUT/classes $OUT/dex $OUT/res-*.zip
mkdir -p $OUT/aar $OUT/gen $OUT/classes $OUT/dex
python -c "import zipfile,sys; zipfile.ZipFile(sys.argv[1]).extractall(sys.argv[2])" $(w $OUT/hermes.aar) $(w $OUT/aar)
"$BT/aapt2.exe" compile --dir common/res -o $OUT/res-common.zip
RES="$OUT/res-common.zip"
if [ -d $APP/res ]; then
	"$BT/aapt2.exe" compile --dir $APP/res -o $OUT/res-app.zip
	RES="$RES $OUT/res-app.zip"
fi
"$BT/aapt2.exe" link -o $OUT/base.apk -I "$(w "$PLATFORM")" --manifest $APP/AndroidManifest.xml \
	--java $OUT/gen --min-sdk-version 26 --target-sdk-version 34 $DEBUG \
	--version-code $VERSION_CODE --version-name $VERSION_NAME $RES

echo "== java"
"$JDK/bin/javac" --release 11 -encoding UTF-8 -nowarn \
	-cp "$(w "$PLATFORM");$(w $OUT/aar/classes.jar)" -d $OUT/classes \
	$(find common/src $APP/src $OUT/gen -name '*.java')
"$BT/d8.bat" --release --min-api 26 --lib "$(w "$PLATFORM")" --output $OUT/dex \
	$(find $OUT/classes -name '*.class') $OUT/aar/classes.jar

echo "== apk"
python - "$(w $OUT/base.apk)" "$(w $OUT/unsigned.apk)" "$(w $OUT/dex/classes.dex)" "$(w $OUT/aar/jni)" "$(w common/assets)" "$(w $APP/assets)" <<'EOF'
import os, shutil, sys, zipfile
base, out, dex, jni, *assets = sys.argv[1:]
shutil.copy(base, out)
with zipfile.ZipFile(out, "a", zipfile.ZIP_DEFLATED) as z:
    z.write(dex, "classes.dex")
    for abi in os.listdir(jni):
        for so in os.listdir(os.path.join(jni, abi)):
            z.write(os.path.join(jni, abi, so), f"lib/{abi}/{so}")
    # files the app reads (the flags), stored: PNGs don't shrink
    for top in assets:
        for root, _, files in os.walk(top):
            for f in files:
                p = os.path.join(root, f)
                z.write(p, "assets/" + os.path.relpath(p, top).replace(os.sep, "/"), zipfile.ZIP_STORED)
EOF
"$BT/zipalign.exe" -f -p 4 $OUT/unsigned.apk $OUT/aligned.apk

if [ ! -f "$KEYSTORE" ] && [ -n "${CI:-}" ]; then
	# a new key would make the release uninstallable over the old one
	echo "no signing key $KEYSTORE (the repository secrets are missing)" >&2
	exit 1
fi
if [ ! -f "$KEYSTORE" ]; then
	echo "== new signing key $KEYSTORE (password in $PASSFILE)"
	python -c "import secrets; print(secrets.token_urlsafe(24))" > "$PASSFILE"
	"$JDK/bin/keytool" -genkeypair -keystore "$(w "$KEYSTORE")" -storepass:file "$(w "$PASSFILE")" \
		-keypass:file "$(w "$PASSFILE")" -alias hermes -keyalg RSA -keysize 3072 -validity 20000 \
		-dname "CN=Hermes" >/dev/null
fi
# the key has the keystore's password (a --key-pass from the same file
# would make apksigner look for a second line)
"$BT/apksigner.bat" sign --ks "$(w "$KEYSTORE")" --ks-pass "file:$(w "$PASSFILE")" \
	--out $APK $OUT/aligned.apk
rm -f $OUT/unsigned.apk $OUT/aligned.apk $OUT/base.apk $APK.idsig
ls -la $APK
