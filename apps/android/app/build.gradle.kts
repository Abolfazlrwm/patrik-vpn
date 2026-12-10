import java.util.Properties

plugins {
    alias(libs.plugins.android.application)
    alias(libs.plugins.kotlin.compose)
    alias(libs.plugins.kotlin.serialization)
}

// Release signing is configured only when keystore.properties exists (never committed).
val keystoreProps = Properties().apply {
    val f = rootProject.file("keystore.properties")
    if (f.exists()) f.inputStream().use { load(it) }
}

android {
    namespace = "com.patrikvpn.android"
    // Current AndroidX/Compose releases require compiling against API 37.1.
    compileSdk {
        version = release(37) {
            minorApiLevel = 1
        }
    }

    defaultConfig {
        applicationId = "com.patrikvpn.android"
        minSdk = 28 // Android 9
        targetSdk = 36
        versionCode = 1
        versionName = "0.1.0"
        // Deployment endpoints are injected at build time (-Ppatrik.apiBaseUrl=..., -Ppatrik.webBaseUrl=...).
        val api = providers.gradleProperty("patrik.apiBaseUrl").getOrElse("https://api.example.com")
        val web = providers.gradleProperty("patrik.webBaseUrl").getOrElse("https://www.example.com")
        buildConfigField("String", "API_BASE_URL", "\"$api\"")
        buildConfigField("String", "WEB_BASE_URL", "\"$web\"")
    }

    signingConfigs {
        if (keystoreProps.isNotEmpty()) {
            create("release") {
                storeFile = rootProject.file(keystoreProps.getProperty("storeFile"))
                storePassword = keystoreProps.getProperty("storePassword")
                keyAlias = keystoreProps.getProperty("keyAlias")
                keyPassword = keystoreProps.getProperty("keyPassword")
            }
        }
    }

    buildTypes {
        release {
            isMinifyEnabled = true
            isShrinkResources = true
            proguardFiles(getDefaultProguardFile("proguard-android-optimize.txt"), "proguard-rules.pro")
            if (keystoreProps.isNotEmpty()) signingConfig = signingConfigs.getByName("release")
        }
        debug {
            applicationIdSuffix = ".debug"
        }
    }

    buildFeatures {
        compose = true
        buildConfig = true
    }

    compileOptions {
        sourceCompatibility = JavaVersion.VERSION_17
        targetCompatibility = JavaVersion.VERSION_17
    }

    testOptions {
        unitTests.isReturnDefaultValues = true
    }

    bundle {
        // The app switches between English and Persian at runtime; language splits
        // would drop the Persian resources on devices whose system language differs.
        language {
            enableSplit = false
        }
    }
}

// Reproducible, reviewable dependency resolution: versions are pinned in
// gradle.lockfile (update with `gradlew :app:dependencies --write-locks`) and the
// lockfile is scanned for known vulnerabilities in CI (osv-scanner).
dependencyLocking {
    lockAllConfigurations()
}

dependencies {
    implementation(libs.androidx.core.ktx)
    implementation(libs.androidx.activity.compose)
    implementation(libs.androidx.lifecycle.runtime.compose)
    implementation(libs.androidx.lifecycle.viewmodel.compose)
    implementation(platform(libs.compose.bom))
    implementation(libs.compose.ui)
    implementation(libs.compose.ui.tooling.preview)
    implementation(libs.compose.material3)
    implementation(libs.compose.material.icons)
    implementation(libs.kotlinx.coroutines.android)
    implementation(libs.kotlinx.serialization.json)
    implementation(libs.okhttp)
    implementation(libs.wireguard.tunnel)

    testImplementation(libs.junit)
    testImplementation(libs.kotlinx.coroutines.test)
    testImplementation(libs.okhttp.mockwebserver)
}
