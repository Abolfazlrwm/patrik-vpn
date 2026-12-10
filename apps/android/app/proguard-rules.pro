# kotlinx.serialization
-keepattributes *Annotation*, InnerClasses
-keepclassmembers class com.patrikvpn.android.data.** {
    *** Companion;
    kotlinx.serialization.KSerializer serializer(...);
}
-keep,includedescriptorclasses class com.patrikvpn.android.data.**$$serializer { *; }

# WireGuard tunnel library (JNI)
-keep class com.wireguard.android.backend.** { *; }
-keep class com.wireguard.crypto.** { *; }
