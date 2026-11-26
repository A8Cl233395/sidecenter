plugins {
    id("com.android.application")
    id("org.jetbrains.kotlin.android")
}

android {
    namespace = "top.sidecenter.display"
    compileSdk = 36

    defaultConfig {
        applicationId = "top.sidecenter.display"
        minSdk = 28
        targetSdk = 35
        versionCode = 1
        versionName = "1.0.0"
    }

    flavorDimensions += "engine"
    productFlavors {
        create("gecko") {
            dimension = "engine"
            versionNameSuffix = "-gecko"
            ndk {
                abiFilters += listOf("arm64-v8a")
            }
        }
        create("webview") {
            dimension = "engine"
            versionNameSuffix = "-webview"
        }
    }

    buildTypes {
        release {
            isMinifyEnabled = false
            proguardFiles(
                getDefaultProguardFile("proguard-android-optimize.txt"),
                "proguard-rules.pro"
            )
        }
    }

    compileOptions {
        sourceCompatibility = JavaVersion.VERSION_17
        targetCompatibility = JavaVersion.VERSION_17
    }

    packaging {
        resources {
            excludes += listOf(
                "META-INF/LICENSE*",
                "META-INF/NOTICE*"
            )
        }
    }
}

kotlin {
    compilerOptions {
        jvmTarget.set(org.jetbrains.kotlin.gradle.dsl.JvmTarget.JVM_17)
    }
}

dependencies {
    implementation("androidx.core:core-ktx:1.15.0")
    implementation("androidx.appcompat:appcompat:1.7.0")
    implementation("com.squareup.okhttp3:okhttp:4.12.0")
    "geckoImplementation"("org.mozilla.geckoview:geckoview-arm64-v8a:148.0.20260309125808")
}
