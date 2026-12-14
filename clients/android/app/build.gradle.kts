plugins {
    id("com.android.application")
    // Screenshot tests rendered on the JVM (Robolectric), no device needed.
    id("io.github.takahirom.roborazzi")
}

// Release signing comes from environment variables (set by CI from repository
// secrets). Without them, release builds use the debug key.
val releaseKeystore: String? = System.getenv("CCOPY_KEYSTORE")

android {
    namespace = "com.crosscopypaste"
    compileSdk = 37
    compileSdkMinor = 2
    buildToolsVersion = "37.0.0"

    defaultConfig {
        applicationId = "com.crosscopypaste"
        minSdk = 29
        targetSdk = 37
        // Room for 9,999 test builds of each version: Google Play takes each number once.
        versionCode = 5110000 + (System.getenv("CCOPY_BUILD")?.toInt() ?: 0)
        versionName = "0.5.11"
        // Google Play's copy (scripts/play-build.sh sets CCOPY_PLAY=1). Play updates it, and its
        // rules forbid pointing to another download: no update card, and "Download update" opens
        // its Play listing. Every other build is the copy from the website.
        buildConfigField("boolean", "PLAY", (System.getenv("CCOPY_PLAY") == "1").toString())
    }

    signingConfigs {
        if (releaseKeystore != null) {
            create("release") {
                storeFile = file(releaseKeystore)
                storePassword = System.getenv("CCOPY_KEYSTORE_PASSWORD")
                keyAlias = System.getenv("CCOPY_KEY_ALIAS")
                keyPassword = System.getenv("CCOPY_KEY_PASSWORD")
            }
        }
    }

    buildTypes {
        release {
            isMinifyEnabled = true
            isShrinkResources = true
            proguardFiles(getDefaultProguardFile("proguard-android-optimize.txt"))
            signingConfig = signingConfigs.findByName("release") ?: signingConfigs.getByName("debug")
        }
    }

    buildFeatures {
        // For BuildConfig.VERSION_NAME: every request says which version this is (ServerClient.APP).
        // And BuildConfig.PLAY, above.
        buildConfig = true
    }

    compileOptions {
        sourceCompatibility = JavaVersion.VERSION_17
        targetCompatibility = JavaVersion.VERSION_17
    }

    testOptions {
        // Robolectric needs the merged manifest and resources.
        unitTests.isIncludeAndroidResources = true
    }

    lint {
        abortOnError = true
        checkReleaseBuilds = true
    }
}

dependencies {
    // Argon2id, HKDF and Ed25519 for Cross Copy Paste Cloud's sign-in (Android
    // has no Argon2, and Ed25519 only from Android 13). R8 keeps only what's used.
    implementation("org.bouncycastle:bcprov-jdk18on:1.87")

    testImplementation("junit:junit:4.13.2")
    // Android has org.json built in; plain JVM tests need the real thing.
    testImplementation("org.json:json:20260814")
    testImplementation("org.robolectric:robolectric:4.18.1")
    testImplementation("io.github.takahirom.roborazzi:roborazzi:1.81.0")
}

// Screenshots live in the tree, so UI changes show up in review.
roborazzi {
    outputDir.set(file("src/test/screenshots"))
}

// Screenshot tests pull Robolectric's Android runtime (~150 MB), so plain
// `test` skips them; they run via recordRoborazziDebug / verifyRoborazziDebug.
val screenshotRun = gradle.startParameter.taskNames.any { "Roborazzi" in it }
tasks.withType<Test>().configureEach {
    if (!screenshotRun) exclude("**/screenshots/**")
}
