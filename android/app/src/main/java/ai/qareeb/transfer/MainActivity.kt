package ai.qareeb.transfer

import android.Manifest
import android.app.Activity
import android.content.ContentValues
import android.content.Intent
import android.content.pm.PackageManager
import android.net.Uri
import android.os.Build
import android.os.Bundle
import android.os.Environment
import android.os.Handler
import android.os.Looper
import android.provider.MediaStore
import android.security.keystore.KeyGenParameterSpec
import android.security.keystore.KeyProperties
import android.view.Gravity
import android.view.View
import android.view.ViewGroup
import android.widget.Button
import android.widget.CheckBox
import android.widget.EditText
import android.widget.LinearLayout
import android.widget.ScrollView
import android.widget.TextView
import android.widget.Toast
import android.app.AlertDialog
import org.json.JSONArray
import org.json.JSONObject
import java.io.BufferedInputStream
import java.io.BufferedOutputStream
import java.io.InputStream
import java.net.URL
import java.net.URLEncoder
import java.security.KeyStore
import java.security.MessageDigest
import java.security.SecureRandom
import java.security.cert.CertificateException
import java.security.cert.X509Certificate
import java.util.UUID
import java.util.concurrent.Executors
import javax.crypto.Cipher
import javax.crypto.KeyGenerator
import javax.crypto.SecretKey
import javax.crypto.spec.GCMParameterSpec
import javax.net.ssl.HostnameVerifier
import javax.net.ssl.HttpsURLConnection
import javax.net.ssl.SSLContext
import javax.net.ssl.TrustManager
import javax.net.ssl.X509TrustManager

class MainActivity : Activity() {
    private val io = Executors.newSingleThreadExecutor()
    private val handler = Handler(Looper.getMainLooper())
    private val prefs by lazy { getSharedPreferences("qareeb", MODE_PRIVATE) }
    private val securePrefs by lazy { SecurePrefs() }
    private var hostField: EditText? = null
    private var codeField: EditText? = null
    private var statusText: TextView? = null
    private var checkCodeText: TextView? = null
    private var trustButton: Button? = null
    private var pairButton: Button? = null
    private var autoBox: CheckBox? = null
    private var baseUrl: String = ""
    @Volatile private var observedFingerprint: String? = null
    private var offersPolling = false
    private val handledOffers = mutableSetOf<String>()

    override fun onCreate(savedInstanceState: Bundle?) {
        super.onCreate(savedInstanceState)
        window.statusBarColor = android.graphics.Color.rgb(246, 248, 247)
        window.navigationBarColor = android.graphics.Color.rgb(246, 248, 247)
        window.decorView.systemUiVisibility = View.SYSTEM_UI_FLAG_LIGHT_STATUS_BAR or View.SYSTEM_UI_FLAG_LIGHT_NAVIGATION_BAR
        buildUi()
        requestNearbyPermissionIfNeeded()
        val savedHost = prefs.getString("host", "") ?: ""
        if (savedHost.isNotBlank()) {
            hostField?.setText(savedHost)
            if (prefs.getString("pin", null) != null) connectUsingSavedPin()
        }
    }

    override fun onPause() {
        handler.removeCallbacksAndMessages(null)
        offersPolling = false
        super.onPause()
    }

    override fun onResume() {
        super.onResume()
        if (securePrefs.get("token") != null && prefs.getString("pin", null) != null) startOfferPolling()
    }

    private fun buildUi() {
        val scroll = ScrollView(this).apply { setBackgroundColor(0xfff4f7f6.toInt()) }
        val root = LinearLayout(this).apply { orientation = LinearLayout.VERTICAL; setPadding(dp(20), dp(26), dp(20), dp(28)) }
        scroll.addView(root)
        setContentView(scroll)

        root.addView(TextView(this).apply { text = "Qareeb"; textSize = 28f; setTextColor(0xff172321.toInt()); typeface = android.graphics.Typeface.DEFAULT_BOLD })
        root.addView(TextView(this).apply { text = "Private file transfer · Android ↔ Windows"; textSize = 14f; setTextColor(0xff6e7b77.toInt()); setPadding(0, dp(3), 0, dp(18)) })

        val connectCard = card(root, "Connect to your PC")
        hostField = EditText(this).apply {
            hint = "PC IP address, e.g. 192.168.1.20"
            inputType = android.text.InputType.TYPE_CLASS_TEXT or android.text.InputType.TYPE_TEXT_VARIATION_URI
            setSingleLine(true)
            setText(prefs.getString("host", ""))
        }
        connectCard.addView(hostField, matchWrap())
        connectCard.addView(TextView(this).apply { text = "On Windows, open Qareeb and copy one of the https://IP:53318 addresses shown on its screen."; textSize = 12f; setTextColor(0xff6e7b77.toInt()); setPadding(0, dp(2), 0, dp(10)) })
        connectCard.addView(button("Check PC identity", false) { inspectPc() }, matchWrap())
        checkCodeText = TextView(this).apply { textSize = 14f; setTextColor(0xff087f68.toInt()); visibility = View.GONE; setPadding(0, dp(12), 0, dp(4)) }
        connectCard.addView(checkCodeText)
        codeField = EditText(this).apply { hint = "Enter the check code shown on Windows"; setSingleLine(true); visibility = View.GONE }
        connectCard.addView(codeField, matchWrap())
        trustButton = button("I checked the code — trust this PC", false) { trustPcAndPair() }.apply { visibility = View.GONE }
        connectCard.addView(trustButton, matchWrap())

        val pairCard = card(root, "Secure pairing")
        statusText = TextView(this).apply { text = "Not connected"; textSize = 13f; setTextColor(0xff52615d.toInt()); setPadding(0, 0, 0, dp(8)) }
        pairCard.addView(statusText)
        pairButton = button("Pair this phone with the PC", false) { requestPairing() }.apply { isEnabled = false }
        pairCard.addView(pairButton, matchWrap())
        pairCard.addView(TextView(this).apply { text = "A one-time code will appear here and on Windows. Compare both screens before approving the request on the PC."; textSize = 12f; setTextColor(0xff6e7b77.toInt()); setPadding(0, dp(8), 0, 0) })

        val sendCard = card(root, "Send files to Windows")
        sendCard.addView(button("Choose files", true) { if (securePrefs.get("token").isNullOrBlank()) toast("Pair with your PC first") else pickFiles() }, matchWrap())
        sendCard.addView(TextView(this).apply { text = "Files are streamed over a pinned, encrypted connection. Nothing is compressed."; textSize = 12f; setTextColor(0xff6e7b77.toInt()); setPadding(0, dp(8), 0, 0) })

        val receiveCard = card(root, "Receive files from Windows")
        autoBox = CheckBox(this).apply {
            text = "Auto-accept from this paired PC"
            textSize = 13f
            buttonTintList = android.content.res.ColorStateList.valueOf(0xff087f68.toInt())
            isChecked = prefs.getBoolean("auto_accept", false)
            setOnCheckedChangeListener { _, checked -> prefs.edit().putBoolean("auto_accept", checked).apply(); toast(if (checked) "Auto-accept on for this paired PC" else "Auto-accept off") }
        }
        receiveCard.addView(autoBox)
        receiveCard.addView(button("Check for files", false) { pollOffers(showToast = true) }, matchWrap())
        receiveCard.addView(TextView(this).apply { text = "When the app is open, new offers are checked periodically. Received files go to Downloads/Qareeb and are never opened automatically."; textSize = 12f; setTextColor(0xff6e7b77.toInt()); setPadding(0, dp(8), 0, 0) })

        val securityCard = card(root, "Security & privacy")
        securityCard.addView(TextView(this).apply { text = "• New pairing needs approval on Windows\n• Auto-accept applies only to this pinned, paired PC\n• TLS certificate changes require re-verification\n• No cloud or online relay\n• Forget this PC to revoke pairing"; textSize = 12f; setTextColor(0xff52615d.toInt()) })
        securityCard.addView(button("Forget this PC", false) { forgetPc() }, matchWrap())
        root.addView(TextView(this).apply { text = "Qareeb alpha · Keep both devices on the same Wi-Fi or hotspot"; textSize = 11f; setTextColor(0xff8a9692.toInt()); gravity = Gravity.CENTER; setPadding(0, dp(16), 0, 0) })
    }

    private fun card(parent: LinearLayout, title: String): LinearLayout {
        val box = LinearLayout(this).apply { orientation = LinearLayout.VERTICAL; setPadding(dp(16), dp(15), dp(16), dp(16)); background = rounded(0xffffffff.toInt(), 16) }
        val lp = LinearLayout.LayoutParams(ViewGroup.LayoutParams.MATCH_PARENT, ViewGroup.LayoutParams.WRAP_CONTENT).apply { bottomMargin = dp(14) }
        parent.addView(box, lp)
        box.addView(TextView(this).apply { text = title; textSize = 16f; setTextColor(0xff172321.toInt()); typeface = android.graphics.Typeface.DEFAULT_BOLD; setPadding(0, 0, 0, dp(10)) })
        return box
    }

    private fun button(label: String, primary: Boolean, action: () -> Unit): Button = Button(this).apply {
        text = label; textSize = 13f; isAllCaps = false; setOnClickListener { action() }
        if (primary) { setTextColor(0xffffffff.toInt()); background = rounded(0xff087f68.toInt(), 11) }
        else { setTextColor(0xff263b35.toInt()); background = rounded(0xffe9f0ed.toInt(), 11) }
    }
    private fun matchWrap() = LinearLayout.LayoutParams(ViewGroup.LayoutParams.MATCH_PARENT, ViewGroup.LayoutParams.WRAP_CONTENT).apply { bottomMargin = dp(5) }
    private fun dp(v: Int) = (v * resources.displayMetrics.density).toInt()
    private fun rounded(color: Int, radius: Int) = android.graphics.drawable.GradientDrawable().apply { setColor(color); cornerRadius = dp(radius).toFloat() }
    private fun toast(s: String) = Toast.makeText(this, s, Toast.LENGTH_LONG).show()
    private fun ui(action: () -> Unit) { runOnUiThread { if (!isFinishing) action() } }
    private fun requestNearbyPermissionIfNeeded() {
        if (Build.VERSION.SDK_INT >= 33 && checkSelfPermission(Manifest.permission.NEARBY_WIFI_DEVICES) != PackageManager.PERMISSION_GRANTED) {
            requestPermissions(arrayOf(Manifest.permission.NEARBY_WIFI_DEVICES), 12)
        }
    }

    private fun normalizeHost(raw: String): String {
        var value = raw.trim().removeSuffix("/")
        value = value.removePrefix("https://").removePrefix("http://")
        if (value.contains("/") || value.contains("@")) throw IllegalArgumentException("Enter only the PC IP address")
        if (!value.contains(":")) value += ":53318"
        return "https://$value"
    }

    private fun inspectPc() {
        val host = try { normalizeHost(hostField?.text?.toString().orEmpty()) } catch (e: Exception) { toast(e.message ?: "Enter the PC IP"); return }
        val oldHost = prefs.getString("host", "") ?: ""
        if (oldHost.isNotBlank() && oldHost != host && (prefs.getString("pin", null) != null || securePrefs.get("token") != null)) {
            AlertDialog.Builder(this).setTitle("Different PC address").setMessage("Changing the PC address clears the saved pairing. Continue?").setNegativeButton("Cancel", null).setPositiveButton("Continue") { _, _ -> clearIdentity(); prefs.edit().putString("host", host).apply(); probePc(host) }.show()
            return
        }
        prefs.edit().putString("host", host).apply()
        baseUrl = host
        probePc(host)
    }

    private fun probePc(host: String) {
        statusText?.text = "Checking PC certificate…"
        io.execute {
            try {
                val data = getJson(host, "/api/info", allowUnpinned = true)
                val fp = observedFingerprint ?: throw Exception("No certificate received")
                val code = fp.take(10).uppercase()
                val serverCode = data.optString("fingerprintCode").uppercase()
                if (code != serverCode) throw Exception("Certificate fingerprint mismatch; stop and check the PC address.")
                ui {
                    baseUrl = host
                    val savedPin = prefs.getString("pin", null)
                    if (savedPin == fp) {
                        checkCodeText?.visibility = View.GONE; codeField?.visibility = View.GONE; trustButton?.visibility = View.GONE
                        statusText?.text = "PC verified · ${data.optString("name")}"
                        pairButton?.isEnabled = true
                        if (!securePrefs.get("token").isNullOrBlank()) startOfferPolling()
                        else requestPairing()
                    } else {
                        checkCodeText?.text = "PC check code: $code\nCompare this with the code displayed on the Windows Qareeb screen."
                        checkCodeText?.visibility = View.VISIBLE; codeField?.visibility = View.VISIBLE; trustButton?.visibility = View.VISIBLE
                        statusText?.text = "Verify the check code before trusting this PC."
                    }
                }
            } catch (e: Exception) { ui { statusText?.text = "Connection failed: ${e.message}"; toast("Could not reach the PC. Check IP, Wi-Fi, and Windows firewall.") } }
        }
    }

    private fun connectUsingSavedPin() {
        baseUrl = prefs.getString("host", "") ?: return
        io.execute {
            try {
                val data = getJson(baseUrl, "/api/info")
                ui { statusText?.text = "PC verified · ${data.optString("name")}"; pairButton?.isEnabled = true; if (securePrefs.get("token").isNullOrBlank()) requestPairing() else startOfferPolling() }
            } catch (e: Exception) { ui { statusText?.text = "PC not reachable: ${e.message}" } }
        }
    }

    private fun trustPcAndPair() {
        val observed = observedFingerprint ?: run { toast("Check the PC again first"); return }
        val typed = codeField?.text?.toString()?.trim()?.replace(" ", "")?.uppercase().orEmpty()
        if (typed != observed.take(10).uppercase()) { toast("Codes do not match. Do not trust this PC."); return }
        prefs.edit().putString("pin", observed).apply()
        statusText?.text = "PC certificate pinned. Starting pairing…"
        checkCodeText?.visibility = View.GONE; codeField?.visibility = View.GONE; trustButton?.visibility = View.GONE
        requestPairing()
    }

    private fun requestPairing() {
        if (baseUrl.isBlank()) baseUrl = prefs.getString("host", "") ?: ""
        if (baseUrl.isBlank() || prefs.getString("pin", null).isNullOrBlank()) { toast("Verify the PC certificate first"); return }
        if (!securePrefs.get("token").isNullOrBlank()) { statusText?.text = "Paired with this PC · auto-accept is ${if (prefs.getBoolean("auto_accept", false)) "on" else "off"}"; startOfferPolling(); return }
        var deviceId = prefs.getString("device_id", null)
        if (deviceId.isNullOrBlank()) { deviceId = UUID.randomUUID().toString(); prefs.edit().putString("device_id", deviceId).apply() }
        var code = prefs.getString("pair_code", null)
        if (code.isNullOrBlank()) { code = makePairCode(); prefs.edit().putString("pair_code", code).apply() }
        val name = Build.MANUFACTURER.replaceFirstChar { it.uppercase() } + " " + Build.MODEL
        val payload = JSONObject().put("id", deviceId).put("name", name).put("code", code)
        statusText?.text = "Pairing request sent. Compare code on both screens: $code"
        pairButton?.isEnabled = false
        io.execute {
            try { postJson(baseUrl, "/api/pair/request", payload, null); pollPairStatus(deviceId!!, code!!) }
            catch (e: Exception) { ui { statusText?.text = "Pairing failed: ${e.message}"; pairButton?.isEnabled = true } }
        }
    }

    private fun pollPairStatus(id: String, code: String) {
        val until = System.currentTimeMillis() + 120_000
        while (System.currentTimeMillis() < until && !isFinishing) {
            val url = "/api/pair/status?id=${enc(id)}&code=${enc(code)}"
            try {
                val result = getJson(baseUrl, url)
                if (result.optString("state") == "paired") {
                    val token = result.getString("token")
                    securePrefs.put("token", token)
                    prefs.edit().remove("pair_code").apply()
                    ui { statusText?.text = "Paired securely with this PC"; pairButton?.text = "Paired"; pairButton?.isEnabled = false; startOfferPolling(); toast("Qareeb pairing complete") }
                    return
                }
            } catch (_: Exception) { }
            Thread.sleep(1800)
        }
        ui { statusText?.text = "Pairing timed out. Recheck the code and try again."; pairButton?.isEnabled = true; prefs.edit().remove("pair_code").apply() }
    }

    private fun startOfferPolling() {
        if (offersPolling) return
        offersPolling = true
        handler.postDelayed(object : Runnable {
            override fun run() {
                if (isFinishing) { offersPolling = false; return }
                pollOffers(false)
                handler.postDelayed(this, 4500)
            }
        }, 1600)
    }

    private fun pollOffers(showToast: Boolean) {
        val token = securePrefs.get("token") ?: return
        io.execute {
            try {
                val arr = getArray(baseUrl, "/api/mobile/offers", token)
                for (i in 0 until arr.length()) {
                    val item = arr.getJSONObject(i); val id = item.optString("id")
                    synchronized(handledOffers) { if (id.isBlank() || handledOffers.contains(id)) continue else handledOffers.add(id) }
                    ui {
                        if (prefs.getBoolean("auto_accept", false)) acceptOffer(item)
                        else AlertDialog.Builder(this).setTitle("File from your PC").setMessage("${item.optString("name")} · ${formatBytes(item.optLong("size"))}\n\nAccept and save to Downloads/Qareeb?").setNegativeButton("Reject") { _, _ -> rejectOffer(id) }.setPositiveButton("Accept") { _, _ -> downloadOffer(item) }.setOnCancelListener { rejectOffer(id) }.show()
                    }
                }
                if (showToast && arr.length() == 0) ui { toast("No pending files") }
            } catch (e: Exception) { if (showToast) ui { toast("Could not check offers: ${e.message}") } }
        }
    }

    private fun acceptOffer(item: JSONObject) = downloadOffer(item)
    private fun rejectOffer(id: String) {
        val token = securePrefs.get("token") ?: return
        io.execute { try { postJson(baseUrl, "/api/mobile/reject", JSONObject().put("id", id), token); synchronized(handledOffers) { handledOffers.remove(id) } } catch (_: Exception) { } }
    }
    private fun downloadOffer(item: JSONObject) {
        val token = securePrefs.get("token") ?: return
        io.execute {
            try {
                val id = item.getString("id")
                val conn = connection(baseUrl, "/api/mobile/download?id=${enc(id)}", token)
                conn.requestMethod = "GET"
                val stream = BufferedInputStream(conn.inputStream)
                val values = ContentValues().apply { put(MediaStore.Downloads.DISPLAY_NAME, safeFileName(item.optString("name"))); put(MediaStore.Downloads.MIME_TYPE, "application/octet-stream"); put(MediaStore.Downloads.RELATIVE_PATH, Environment.DIRECTORY_DOWNLOADS + "/Qareeb"); put(MediaStore.Downloads.IS_PENDING, 1) }
                val uri = contentResolver.insert(MediaStore.Downloads.EXTERNAL_CONTENT_URI, values) ?: throw Exception("Cannot create Downloads file")
                try {
                    contentResolver.openOutputStream(uri, "w")!!.use { out -> stream.use { input -> input.copyTo(out, 128 * 1024) } }
                    values.clear(); values.put(MediaStore.Downloads.IS_PENDING, 0); contentResolver.update(uri, values, null, null)
                    ui { toast("Received: ${item.optString("name")}") }
                } catch (e: Exception) { contentResolver.delete(uri, null, null); throw e }
                finally { conn.disconnect() }
            } catch (e: Exception) { ui { toast("Receive failed: ${e.message}") } }
        }
    }

    private fun pickFiles() { val i = Intent(Intent.ACTION_OPEN_DOCUMENT).apply { addCategory(Intent.CATEGORY_OPENABLE); type = "*/*"; putExtra(Intent.EXTRA_ALLOW_MULTIPLE, true) }; startActivityForResult(i, 41) }
    @Deprecated("Android activity result callback for broad document selection")
    override fun onActivityResult(requestCode: Int, resultCode: Int, data: Intent?) { super.onActivityResult(requestCode, resultCode, data); if (requestCode != 41 || resultCode != Activity.RESULT_OK || data == null) return; val uris = mutableListOf<Uri>(); data.clipData?.let { for (i in 0 until it.itemCount) uris.add(it.getItemAt(i).uri) }; if (uris.isEmpty()) data.data?.let { uris.add(it) }; if (uris.isNotEmpty()) uploadUris(uris) }

    private fun uploadUris(uris: List<Uri>) {
        val token = securePrefs.get("token") ?: return
        statusText?.text = "Sending ${uris.size} file(s)…"
        io.execute {
            try {
                for (uri in uris) {
                    val name = queryName(uri) ?: "shared-file"
                    val conn = connection(baseUrl, "/api/mobile/upload", token)
                    val boundary = "----Qareeb" + UUID.randomUUID().toString().replace("-", "")
                    conn.requestMethod = "POST"; conn.doOutput = true; conn.setRequestProperty("Content-Type", "multipart/form-data; boundary=$boundary"); conn.setChunkedStreamingMode(128 * 1024)
                    BufferedOutputStream(conn.outputStream).use { out ->
                        out.write("--$boundary\r\nContent-Disposition: form-data; name=\"files\"; filename=\"${safeHeaderName(name)}\"\r\nContent-Type: application/octet-stream\r\n\r\n".toByteArray())
                        contentResolver.openInputStream(uri)!!.use { input -> input.copyTo(out, 128 * 1024) }
                        out.write("\r\n--$boundary--\r\n".toByteArray())
                    }
                    val code = conn.responseCode
                    if (code !in 200..299) throw Exception(conn.errorStream?.bufferedReader()?.readText() ?: "HTTP $code")
                    conn.disconnect()
                }
                ui { statusText?.text = "Sent ${uris.size} file(s) to this PC"; toast("Files sent to Downloads/Qareeb on PC") }
            } catch (e: Exception) { ui { statusText?.text = "Send failed: ${e.message}"; toast("File send failed: ${e.message}") } }
        }
    }

    private fun queryName(uri: Uri): String? = try { contentResolver.query(uri, arrayOf(android.provider.OpenableColumns.DISPLAY_NAME), null, null, null)?.use { if (it.moveToFirst()) it.getString(0) else null } } catch (_: Exception) { null }
    private fun safeFileName(s: String) = s.substringAfterLast('/').substringAfterLast('\\').filter { it.code >= 32 && it != '/' && it != '\\' }.take(160).ifBlank { "received-file" }
    private fun safeHeaderName(s: String) = safeFileName(s).replace("\"", "_").replace("\r", "_").replace("\n", "_")
    private fun formatBytes(n: Long): String = when { n < 1024 -> "$n B"; n < 1024 * 1024 -> "%.1f KB".format(n / 1024.0); n < 1024L * 1024 * 1024 -> "%.1f MB".format(n / (1024.0 * 1024)); else -> "%.2f GB".format(n / (1024.0 * 1024 * 1024)) }
    private fun makePairCode(): String { val chars = "ABCDEFGHJKLMNPQRSTUVWXYZ23456789"; val bytes = ByteArray(12); SecureRandom().nextBytes(bytes); return bytes.joinToString("") { chars[it.toInt().and(0xff) % chars.length].toString() } }

    private fun forgetPc() {
        AlertDialog.Builder(this).setTitle("Forget paired PC?").setMessage("This removes the saved certificate pin and pairing token from this phone. Also remove this phone from the Windows trusted-device list.").setNegativeButton("Cancel", null).setPositiveButton("Forget") { _, _ -> clearIdentity(); statusText?.text = "PC forgotten"; pairButton?.isEnabled = false; toast("Local pairing cleared") }.show()
    }
    private fun clearIdentity() { securePrefs.remove("token"); prefs.edit().remove("pin").remove("host").remove("pair_code").remove("device_id").apply(); handledOffers.clear(); baseUrl = "" }

    private fun getJson(host: String, path: String, allowUnpinned: Boolean = false): JSONObject {
        val c = connection(host, path, null, allowUnpinned); c.requestMethod = "GET"; return try { JSONObject(c.inputStream.bufferedReader().use { it.readText() }) } finally { c.disconnect() }
    }
    private fun getJson(path: String): JSONObject = getJson(baseUrl, path)
    private fun getArray(host: String, path: String, token: String): JSONArray { val c=connection(host,path,token);c.requestMethod="GET";return try{JSONArray(c.inputStream.bufferedReader().use{it.readText()})}finally{c.disconnect()} }
    private fun postJson(host: String,path: String,obj: JSONObject,token: String?): JSONObject { val c=connection(host,path,token);c.requestMethod="POST";c.doOutput=true;c.setRequestProperty("Content-Type","application/json");c.outputStream.use{it.write(obj.toString().toByteArray())};return try{JSONObject(c.inputStream.bufferedReader().use{it.readText()})}finally{c.disconnect()} }
    private fun enc(s: String) = URLEncoder.encode(s,"UTF-8")

    private fun connection(host: String, path: String, token: String? = null, allowUnpinned: Boolean = false): HttpsURLConnection {
        val pin = prefs.getString("pin", null)
        val trust = object : X509TrustManager {
            override fun getAcceptedIssuers(): Array<X509Certificate> = emptyArray()
            override fun checkClientTrusted(chain: Array<out X509Certificate>?, authType: String?) { throw CertificateException("Client certificate not used") }
            override fun checkServerTrusted(chain: Array<out X509Certificate>?, authType: String?) {
                if (chain.isNullOrEmpty()) throw CertificateException("Missing server certificate")
                val fp = MessageDigest.getInstance("SHA-256").digest(chain!![0].encoded).joinToString("") { "%02x".format(it) }
                observedFingerprint = fp
                if (pin != null && !pin.equals(fp, true)) throw CertificateException("PC certificate changed; re-verify before trusting")
                if (pin == null && !allowUnpinned) throw CertificateException("PC has not been verified")
            }
        }
        val ctx = SSLContext.getInstance("TLS"); ctx.init(null, arrayOf<TrustManager>(trust), SecureRandom())
        val url = URL(host.trimEnd('/') + path)
        val c = url.openConnection() as HttpsURLConnection
        c.sslSocketFactory = ctx.socketFactory
        c.hostnameVerifier = HostnameVerifier { _, _ -> true } // identity is pinned by SHA-256 above
        c.connectTimeout = 5500; c.readTimeout = 15000
        if (!token.isNullOrBlank()) c.setRequestProperty("Authorization", "Bearer $token")
        return c
    }

    private inner class SecurePrefs {
        private val alias = "qareeb-aes-key"
        private fun key(): SecretKey {
            val store = KeyStore.getInstance("AndroidKeyStore").apply { load(null) }
            val existing = store.getKey(alias, null) as? SecretKey
            if (existing != null) return existing
            val gen = KeyGenerator.getInstance(KeyProperties.KEY_ALGORITHM_AES, "AndroidKeyStore")
            gen.init(KeyGenParameterSpec.Builder(alias, KeyProperties.PURPOSE_ENCRYPT or KeyProperties.PURPOSE_DECRYPT).setBlockModes(KeyProperties.BLOCK_MODE_GCM).setEncryptionPaddings(KeyProperties.ENCRYPTION_PADDING_NONE).setRandomizedEncryptionRequired(true).build())
            return gen.generateKey()
        }
        fun put(name: String, value: String) { val c=Cipher.getInstance("AES/GCM/NoPadding");c.init(Cipher.ENCRYPT_MODE,key());val iv=c.iv;val encrypted=c.doFinal(value.toByteArray());val encoded=android.util.Base64.encodeToString(iv,android.util.Base64.NO_WRAP)+"."+android.util.Base64.encodeToString(encrypted,android.util.Base64.NO_WRAP);prefs.edit().putString("secure_$name",encoded).apply() }
        fun get(name: String): String? { val raw=prefs.getString("secure_$name",null)?:return null;return try{val p=raw.split(".",limit=2);val iv=android.util.Base64.decode(p[0],android.util.Base64.NO_WRAP);val enc=android.util.Base64.decode(p[1],android.util.Base64.NO_WRAP);val c=Cipher.getInstance("AES/GCM/NoPadding");c.init(Cipher.DECRYPT_MODE,key(),GCMParameterSpec(128,iv));String(c.doFinal(enc))}catch(_:Exception){null} }
        fun remove(name:String){prefs.edit().remove("secure_$name").apply()}
    }
}
