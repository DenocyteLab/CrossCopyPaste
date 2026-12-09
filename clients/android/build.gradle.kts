// Every file the build downloads and runs is checked against gradle/verification-metadata.xml
// (SHA-256). After changing a version here or in app/build.gradle.kts, run
//   ./gradlew --write-verification-metadata sha256 test lint assembleRelease bundleRelease
// and review what it adds; aapt2 for Mac and Windows goes in by hand (this
// computer only fetches its own).
plugins {
    id("com.android.application") version "9.5.3" apply false
    id("io.github.takahirom.roborazzi") version "1.81.0" apply false
    // AGP's built-in Kotlin uses this newer Kotlin instead of the one AGP ships with.
    id("org.jetbrains.kotlin.android") version "2.5.0" apply false
}
