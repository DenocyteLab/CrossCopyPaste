# Build the Android APK without installing Android Studio:
#   docker build -o dist clients/android
# The APK lands in ./dist/. Without signing secrets it is signed with a
# throwaway debug key (fine for personal use; see README for release signing).
FROM eclipse-temurin:27-jdk-resolute AS sdk
ENV ANDROID_HOME=/opt/android-sdk
ENV PATH=$PATH:$ANDROID_HOME/cmdline-tools/latest/bin
RUN apt-get update && apt-get install -y --no-install-recommends unzip curl && rm -rf /var/lib/apt/lists/* \
 && curl -fsSL -o /tmp/tools.zip https://dl.google.com/android/repository/commandlinetools-linux-16111833_latest.zip \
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
