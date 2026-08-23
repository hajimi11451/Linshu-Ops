package com.example.backend.security;

import com.example.backend.config.EncryptionProperties;
import org.junit.jupiter.api.Test;

import java.nio.charset.StandardCharsets;
import java.util.Base64;

import static org.junit.jupiter.api.Assertions.*;

/**
 * {@link EncryptionService} 单元测试：纯内存，不依赖 Spring 上下文、数据库或网络。
 */
public class EncryptionServiceTest {

    private static final String VALID_KEY = Base64.getEncoder()
            .encodeToString("01234567890123456789012345678901".getBytes(StandardCharsets.UTF_8));

    private EncryptionService newService(String key) {
        EncryptionProperties props = new EncryptionProperties();
        props.setKey(key);
        props.setAlgorithm("AES/CBC/PKCS5Padding");
        props.setIvLength(16);
        return new EncryptionService(props);
    }

    @Test
    public void testEncryptDecryptRoundTrip() {
        EncryptionService service = newService(VALID_KEY);
        String plain = "P@ssw0rd!服务器密码";

        String encrypted = service.encrypt(plain);
        assertNotEquals(plain, encrypted);
        assertEquals(plain, service.decrypt(encrypted));
    }

    @Test
    public void testEncryptProducesPrefixedCiphertext() {
        EncryptionService service = newService(VALID_KEY);

        String encrypted = service.encrypt("secret123");

        assertTrue(service.isEncrypted(encrypted));
        assertTrue(encrypted.startsWith(EncryptionService.CIPHER_PREFIX));
    }

    @Test
    public void testEncryptIsRandomized() {
        EncryptionService service = newService(VALID_KEY);

        String first = service.encrypt("same-password");
        String second = service.encrypt("same-password");

        // 相同明文两次加密结果不同（随机 IV）
        assertNotEquals(first, second);
        // 但都能解密回原文
        assertEquals("same-password", service.decrypt(first));
        assertEquals("same-password", service.decrypt(second));
    }

    @Test
    public void testEncryptEmptyOrNullPassthrough() {
        EncryptionService service = newService(VALID_KEY);

        assertNull(service.encrypt(null));
        assertEquals("", service.encrypt(""));
    }

    @Test
    public void testDecryptPlaintextPassthrough() {
        EncryptionService service = newService(VALID_KEY);

        // 历史明文（无前缀）原样透传，兼容迁移过渡期
        assertEquals("legacy-plaintext", service.decrypt("legacy-plaintext"));
    }

    @Test
    public void testDecryptEmptyOrNullPassthrough() {
        EncryptionService service = newService(VALID_KEY);

        assertNull(service.decrypt(null));
        assertEquals("", service.decrypt(""));
    }

    @Test
    public void testDecryptTamperedCiphertextThrows() {
        EncryptionService service = newService(VALID_KEY);

        // 前缀存在但内容不是合法密文 → 抛明确异常，不返回垃圾
        assertThrows(IllegalStateException.class, () -> service.decrypt("AES:!!not-valid-base64"));
    }

    @Test
    public void testEncryptAlreadyEncryptedIsIdempotent() {
        EncryptionService service = newService(VALID_KEY);
        String encrypted = service.encrypt("password");

        // 已加密内容不再重复加密
        assertEquals(encrypted, service.encrypt(encrypted));
    }

    @Test
    public void testMissingKeyThrows() {
        EncryptionProperties empty = new EncryptionProperties();
        empty.setKey("");
        assertThrows(IllegalStateException.class, () -> new EncryptionService(empty));
    }

    @Test
    public void testInvalidBase64KeyThrows() {
        assertThrows(IllegalStateException.class, () -> newService("不是base64!!"));
    }

    @Test
    public void testWrongLengthKeyThrows() {
        // 24 字节（AES-192 长度），非 32 字节 → 拒绝
        String shortKey = Base64.getEncoder()
                .encodeToString("012345678901234567890123".getBytes(StandardCharsets.UTF_8));
        assertThrows(IllegalStateException.class, () -> newService(shortKey));
    }
}
