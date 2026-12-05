plugins {
    id("com.android.application")
    id("org.jetbrains.kotlin.android")
}

android {
    namespace = "org.xibo.player"
    compileSdk = 35

    defaultConfig {
        applicationId = "org.xibo.player"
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
