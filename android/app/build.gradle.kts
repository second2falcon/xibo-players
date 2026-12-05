plugins {
    id("com.android.application")
    id("org.jetbrains.kotlin.android")
}

android {
    namespace = "io.github.second2falcon.openplayer"
    compileSdk = 35

    defaultConfig {
        applicationId = "io.github.second2falcon.openplayer"
        minSdk = 24
        targetSdk = 35
        versionCode = 1
        versionName = "0.1.0"
    }

    compileOptions {
        sourceCompatibility = JavaVersion.VERSION_17
        targetCompatibility = JavaVersion.VERSION_17
    }
    kotlinOptions { jvmTarget = "17" }
}

dependencies {
    // Go player core, built by `gomobile bind` into libs/core.aar (see ../README.md).
    implementation(files("libs/core.aar"))
}

// APK comes out as open-player-for-xibo-<version>-debug.apk instead of app-debug.apk.
base { archivesName.set("open-player-for-xibo-${android.defaultConfig.versionName}") }
