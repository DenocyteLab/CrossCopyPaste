plugins {
    id("com.android.application") version "9.5.3" apply false
    id("io.github.takahirom.roborazzi") version "1.79.0" apply false
    // AGP's built-in Kotlin uses this newer Kotlin instead of the one AGP ships with.
    id("org.jetbrains.kotlin.android") version "2.4.21" apply false
}
