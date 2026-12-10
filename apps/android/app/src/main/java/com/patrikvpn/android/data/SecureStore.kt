package com.patrikvpn.android.data

import android.content.Context
import android.content.SharedPreferences
import android.security.keystore.KeyGenParameterSpec
import android.security.keystore.KeyProperties
import android.util.Base64
import android.util.Log
import androidx.core.content.edit
import java.security.GeneralSecurityException
import java.security.KeyStore
import javax.crypto.Cipher
import javax.crypto.KeyGenerator
import javax.crypto.SecretKey
import javax.crypto.spec.GCMParameterSpec

/**
 * Small encrypted key-value store for secrets (refresh token, WireGuard private
 * key, cached connection plan).
 *
 * Values are sealed with AES-256-GCM under a non-exportable key held by the
 * Android Keystore (hardware-backed where the device supports it); the entry
 * name is bound as associated data so ciphertexts cannot be swapped between
 * slots. Backups are disabled for the app, so secrets never leave the device.
 * If the keystore key becomes unusable (e.g. after a device restore), values
 * read as absent and the app asks the user to sign in again.
 */
class SecureStore(context: Context) : TokenStore {
    private val prefs: SharedPreferences =
        context.getSharedPreferences("patrik_secure", Context.MODE_PRIVATE)
    private val lock = Any()

    fun get(name: String): String? = synchronized(lock) {
        val sealed = prefs.getString(name, null) ?: return null
        return try {
            val raw = Base64.decode(sealed, Base64.NO_WRAP)
            if (raw.size <= IV_BYTES) return null
            val cipher = Cipher.getInstance(TRANSFORMATION)
            cipher.init(Cipher.DECRYPT_MODE, key(), GCMParameterSpec(TAG_BITS, raw, 0, IV_BYTES))
            cipher.updateAAD(name.toByteArray(Charsets.UTF_8))
            String(cipher.doFinal(raw, IV_BYTES, raw.size - IV_BYTES), Charsets.UTF_8)
        } catch (e: GeneralSecurityException) {
            Log.w(TAG, "discarding unreadable secret '$name': ${e.javaClass.simpleName}")
            prefs.edit { remove(name) }
            null
        } catch (e: IllegalArgumentException) {
            prefs.edit { remove(name) }
            null
        }
    }

    fun put(name: String, value: String?) {
        synchronized(lock) {
            if (value == null) {
                prefs.edit(commit = true) { remove(name) }
                return
            }
            val cipher = Cipher.getInstance(TRANSFORMATION)
            cipher.init(Cipher.ENCRYPT_MODE, key())
            cipher.updateAAD(name.toByteArray(Charsets.UTF_8))
            val ciphertext = cipher.doFinal(value.toByteArray(Charsets.UTF_8))
            val iv = cipher.iv
            check(iv.size == IV_BYTES) { "unexpected GCM IV length" }
            val sealed = Base64.encodeToString(iv + ciphertext, Base64.NO_WRAP)
            // commit: secrets must be durable before success is reported (e.g. a rotated key).
            prefs.edit(commit = true) { putString(name, sealed) }
        }
    }

    fun clear(vararg names: String) {
        synchronized(lock) {
            prefs.edit(commit = true) { names.forEach { remove(it) } }
        }
    }

    override fun refreshToken(): String? = get(KEY_REFRESH)

    override fun saveRefreshToken(token: String?) {
        put(KEY_REFRESH, token)
    }

    private fun key(): SecretKey {
        val keyStore = KeyStore.getInstance(ANDROID_KEYSTORE).apply { load(null) }
        (keyStore.getEntry(KEY_ALIAS, null) as? KeyStore.SecretKeyEntry)?.let { return it.secretKey }
        val generator = KeyGenerator.getInstance(KeyProperties.KEY_ALGORITHM_AES, ANDROID_KEYSTORE)
        generator.init(
            KeyGenParameterSpec.Builder(KEY_ALIAS, KeyProperties.PURPOSE_ENCRYPT or KeyProperties.PURPOSE_DECRYPT)
                .setBlockModes(KeyProperties.BLOCK_MODE_GCM)
                .setEncryptionPaddings(KeyProperties.ENCRYPTION_PADDING_NONE)
                .setKeySize(256)
                .setRandomizedEncryptionRequired(true)
                .build(),
        )
        return generator.generateKey()
    }

    companion object {
        const val KEY_REFRESH = "refresh_token"
        const val KEY_WG_PRIVATE = "wg_private_key"
        const val KEY_DEVICE_ID = "device_id"
        const val KEY_USER = "cached_user"
        const val KEY_PLAN = "connection_plan"

        private const val TAG = "SecureStore"
        private const val ANDROID_KEYSTORE = "AndroidKeyStore"
        private const val KEY_ALIAS = "patrik_secure_store_v1"
        private const val TRANSFORMATION = "AES/GCM/NoPadding"
        private const val IV_BYTES = 12
        private const val TAG_BITS = 128
    }
}
