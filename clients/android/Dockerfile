# Build the Android APK without installing Android Studio:
#   docker build -o dist clients/android
# The APK lands in ./dist/. Without signing secrets it is signed with a
# throwaway debug key (fine for personal use; see README for release signing).
#
# What it downloads is pinned: the image by digest, the command-line tools by
# SHA-256 (sdkmanager checks what it installs against Google's own list), and
# the build's dependencies by gradle/verification-metadata.xml.
FROM eclipse-temurin:27.0.1.1_4-jdk-resolute@sha256:3240edc68020ae7017f807988f1cae752b5d083879a351c1f28dc6b270a084a2 AS sdk
ENV ANDROID_HOME=/opt/android-sdk
ENV PATH=$PATH:$ANDROID_HOME/cmdline-tools/latest/bin
ARG TOOLS=commandlinetools-linux-17093898_latest.zip
ARG TOOLS_SHA256=c71a5ad028f8cd0ed744b0876beb0007f93d082a7ba3e215685bb2b6420da9d3
RUN apt-get update && apt-get install -y --no-install-recommends unzip curl && rm -rf /var/lib/apt/lists/* \
 && curl -fsSL -o /tmp/tools.zip https://dl.google.com/android/repository/$TOOLS \
 && echo "$TOOLS_SHA256  /tmp/tools.zip" | sha256sum -c - \
 && mkdir -p $ANDROID_HOME/cmdline-tools && unzip -q /tmp/tools.zip -d $ANDROID_HOME/cmdline-tools \
 && mv $ANDROID_HOME/cmdline-tools/cmdline-tools $ANDROID_HOME/cmdline-tools/latest && rm /tmp/tools.zip \
 && yes | sdkmanager --licenses >/dev/null \
 && sdkmanager --install "platforms;android-37.2" "build-tools;37.0.0" "platform-tools" >/dev/null

FROM sdk AS build
WORKDIR /src
COPY . .
RUN ./gradlew --no-daemon -q test lint assembleRelease

FROM scratch
COPY --from=build /src/app/build/outputs/apk/release/*.apk /
