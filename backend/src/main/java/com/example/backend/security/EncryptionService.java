package com.example.backend.security;

import com.example.backend.config.EncryptionProperties;
import org.springframework.stereotype.Service;
import org.springframework.util.StringUtils;

import javax.crypto.Cipher;
import javax.crypto.spec.IvParameterSpec;
import javax.crypto.spec.SecretKeySpec;
import java.nio.charset.StandardCharsets;
import java.security.SecureRandom;
import java.util.Base64;

/**
 * 对称加解密服务，用于敏感字段（如服务器 SSH 密码）的加密存储。
 *
 * <p>密文格式：{@code AES:Base64(iv ‖ ciphertext)}，带 {@value CIPHER_PREFIX} 前缀，
 * 便于区分历史明文与密文、避免重复加密，并支持存量数据的幂等迁移。</p>
 */
@Service
public class EncryptionService {

    /** 密文前缀，用于识别已加密内容。 */
    public static final String CIPHER_PREFIX = "AES:";

    private static final String KEY_ALGORITHM = "AES";

    private final String algorithm;
    private final int ivLength;
    private final SecretKeySpec secretKey;
    private final SecureRandom secureRandom = new SecureRandom();

    public EncryptionService(EncryptionProperties properties) {
        this.algorithm = StringUtils.hasText(properties.getAlgorithm())
                ? properties.getAlgorithm()
                : "AES/CBC/PKCS5Padding";
        this.ivLength = properties.getIvLength() > 0 ? properties.getIvLength() : 16;
        this.secretKey = buildKey(properties.getKey());
    }

    private SecretKeySpec buildKey(String base64Key) {
        if (!StringUtils.hasText(base64Key)) {
            throw new IllegalStateException("加密密钥未配置：请设置环境变量 ENCRYPTION_KEY（Base64 编码的 32 字节密钥）。");
        }
        byte[] keyBytes;
        try {
            keyBytes = Base64.getDecoder().decode(base64Key.trim());
        } catch (IllegalArgumentException e) {
            throw new IllegalStateException("加密密钥不是合法的 Base64：请检查 ENCRYPTION_KEY。", e);
        }
        if (keyBytes.length != 32) {
            throw new IllegalStateException("加密密钥长度必须为 32 字节（AES-256），当前为 " + keyBytes.length + " 字节。");
        }
        return new SecretKeySpec(keyBytes, KEY_ALGORITHM);
    }

    /**
     * 加密明文；空值或已加密值原样返回（幂等）。
     */
    public String encrypt(String plaintext) {
        if (!StringUtils.hasText(plaintext)) {
            return plaintext;
        }
        if (isEncrypted(plaintext)) {
            return plaintext;
        }
        try {
            byte[] iv = new byte[ivLength];
            secureRandom.nextBytes(iv);

            Cipher cipher = Cipher.getInstance(algorithm);
            cipher.init(Cipher.ENCRYPT_MODE, secretKey, new IvParameterSpec(iv));
            byte[] encrypted = cipher.doFinal(plaintext.getBytes(StandardCharsets.UTF_8));

            byte[] combined = new byte[iv.length + encrypted.length];
            System.arraycopy(iv, 0, combined, 0, iv.length);
            System.arraycopy(encrypted, 0, combined, iv.length, encrypted.length);
            return CIPHER_PREFIX + Base64.getEncoder().encodeToString(combined);
        } catch (Exception e) {
            throw new IllegalStateException("密码加密失败。", e);
        }
    }

    /**
     * 解密；空值或非密文（无 {@value CIPHER_PREFIX} 前缀）原样透传，兼容历史明文。
     */
    public String decrypt(String value) {
        if (!StringUtils.hasText(value)) {
            return value;
        }
        if (!isEncrypted(value)) {
            return value;
        }
        try {
            String payload = value.substring(CIPHER_PREFIX.length());
            byte[] combined = Base64.getDecoder().decode(payload);

            byte[] iv = new byte[ivLength];
            System.arraycopy(combined, 0, iv, 0, ivLength);

            byte[] encrypted = new byte[combined.length - ivLength];
            System.arraycopy(combined, ivLength, encrypted, 0, encrypted.length);

            Cipher cipher = Cipher.getInstance(algorithm);
            cipher.init(Cipher.DECRYPT_MODE, secretKey, new IvParameterSpec(iv));
            byte[] decrypted = cipher.doFinal(encrypted);
            return new String(decrypted, StandardCharsets.UTF_8);
        } catch (Exception e) {
            throw new IllegalStateException("密码解密失败（密文可能已损坏或密钥不匹配）。", e);
        }
    }

    /**
     * 判断是否已是密文。
     */
    public boolean isEncrypted(String value) {
        return value != null && value.startsWith(CIPHER_PREFIX);
    }
}
