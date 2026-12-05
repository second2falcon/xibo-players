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

    // Release key comes from CI secrets (see ../README.md). Without them, e.g. a local build,
    // the release APK is signed with the debug key so it still installs.
    signingConfigs {
        create("release") {
            System.getenv("KEYSTORE_FILE")?.let { storeFile = file(it) }
            storePassword = System.getenv("KEYSTORE_PASSWORD")
            keyAlias = System.getenv("KEY_ALIAS")
            keyPassword = System.getenv("KEY_PASSWORD")
        }
    }
    buildTypes {
        release {
            // ponytail: no R8/minify; the gomobile classes would need keep rules. Add when APK size matters.
            signingConfig = signingConfigs.getByName(
                if (System.getenv("KEYSTORE_FILE") != null) "release" else "debug")
        }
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

// APK comes out as open-player-for-xibo-<version>-release.apk instead of app-release.apk.
base { archivesName.set("open-player-for-xibo-${android.defaultConfig.versionName}") }
