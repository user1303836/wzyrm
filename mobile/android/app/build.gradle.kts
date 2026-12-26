import java.io.File

plugins {
    id("com.android.application")
    id("org.jetbrains.kotlin.android")
}

val resolvedVersionCode = (findProperty("versionCode") as? String)?.trim()?.toIntOrNull()
val resolvedVersionName = (findProperty("versionName") as? String)
    ?.trim()
    ?.removePrefix("v")
    ?.takeIf { it.isNotEmpty() }

val releaseKeystorePath = System.getenv("ANDROID_KEYSTORE_PATH")?.trim().orEmpty()
val releaseKeystorePassword = System.getenv("ANDROID_KEYSTORE_PASSWORD").orEmpty()
val releaseKeyAlias = System.getenv("ANDROID_KEY_ALIAS")?.trim().orEmpty()
val releaseKeyPassword = System.getenv("ANDROID_KEY_PASSWORD").orEmpty()
val releaseKeystoreFile = releaseKeystorePath.takeIf { it.isNotEmpty() }?.let { path ->
    val candidate = File(path)
    if (candidate.isAbsolute) candidate else rootProject.file(path)
}
val hasReleaseSigning = releaseKeystoreFile != null &&
    releaseKeystoreFile.isFile &&
    releaseKeystorePassword.isNotBlank() &&
    releaseKeyAlias.isNotEmpty() &&
    releaseKeyPassword.isNotBlank()
val allowDebugReleaseSigning = providers.gradleProperty("wzyrmAllowDebugReleaseSigning")
    .orElse(providers.environmentVariable("WZYRM_ALLOW_DEBUG_RELEASE_SIGNING"))
    .orNull == "true" && listOf(releaseKeystorePath, releaseKeystorePassword, releaseKeyAlias, releaseKeyPassword,
        System.getenv("ANDROID_KEYSTORE_BASE64")).all { it.isNullOrEmpty() }

android {
    namespace = "io.wzyrm.android"
    compileSdk = 35

    defaultConfig {
        applicationId = "io.wzyrm.android"
        minSdk = 29
        targetSdk = 35
        versionCode = resolvedVersionCode ?: 37
        versionName = resolvedVersionName ?: "0.4.31"

        testInstrumentationRunner = "androidx.test.runner.AndroidJUnitRunner"
    }

    signingConfigs {
        if (hasReleaseSigning) {
            create("release") {
                storeFile = releaseKeystoreFile
                storePassword = releaseKeystorePassword
                keyAlias = releaseKeyAlias
                keyPassword = releaseKeyPassword
            }
        }
    }

    buildTypes {
        debug {
            versionNameSuffix = "-debug"
        }
        release {
            isMinifyEnabled = true
            isShrinkResources = true
            proguardFiles(
                getDefaultProguardFile("proguard-android-optimize.txt"),
                "proguard-rules.pro"
            )
            signingConfig = when {
                hasReleaseSigning -> signingConfigs.getByName("release")
                allowDebugReleaseSigning -> signingConfigs.getByName("debug")
                else -> null
            }
        }
    }

    compileOptions {
        sourceCompatibility = JavaVersion.VERSION_17
        targetCompatibility = JavaVersion.VERSION_17
    }

    kotlinOptions {
        jvmTarget = "17"
    }

    buildFeatures {
        buildConfig = true
    }

    testOptions {
        unitTests.isReturnDefaultValues = true
    }
}

if (!hasReleaseSigning) {
    val checkReleaseSigning = tasks.register("checkReleaseSigning") {
        doLast {
            if (!allowDebugReleaseSigning) throw GradleException(
                "Release signing requires a permanent keystore. Set ANDROID_KEYSTORE_PATH to an existing file " +
                    "(in CI decode ANDROID_KEYSTORE_BASE64), ANDROID_KEYSTORE_PASSWORD, ANDROID_KEY_ALIAS and " +
                    "ANDROID_KEY_PASSWORD. See mobile/android/README.md. For local testing only, unset all " +
                    "signing credentials and pass -PwzyrmAllowDebugReleaseSigning=true."
            )
            logger.warn("Debug-signed release for local testing only. Do not distribute this build.")
        }
    }
    tasks.configureEach {
        if (name in setOf("packageRelease", "packageReleaseBundle", "signReleaseBundle", "assembleRelease", "bundleRelease")) {
            dependsOn(checkReleaseSigning)
        }
    }
}

dependencies {
    implementation("androidx.core:core-ktx:1.15.0")
    implementation("androidx.appcompat:appcompat:1.7.0")
    implementation("androidx.activity:activity-ktx:1.9.3")
    implementation("androidx.lifecycle:lifecycle-runtime-ktx:2.8.7")
    implementation("androidx.webkit:webkit:1.12.1")
    implementation("com.google.android.material:material:1.12.0")
    implementation("androidx.swiperefreshlayout:swiperefreshlayout:1.1.0")
    implementation("com.squareup.okhttp3:okhttp:4.12.0")
    implementation("org.jetbrains.kotlinx:kotlinx-coroutines-android:1.9.0")

    testImplementation("junit:junit:4.13.2")
    testImplementation("com.squareup.okhttp3:mockwebserver:4.12.0")
    testImplementation("org.jetbrains.kotlinx:kotlinx-coroutines-test:1.9.0")
    testImplementation("org.json:json:20240303")
}
