package com.example.backend.config;

import lombok.Getter;
import lombok.Setter;
import org.springframework.boot.context.properties.ConfigurationProperties;
import org.springframework.stereotype.Component;

/**
 * 加密配置绑定，对应 application.yml 中的 encryption.* 配置。
 */
@Getter
@Setter
@Component
@ConfigurationProperties(prefix = "encryption")
public class EncryptionProperties {

    /** Base64 编码的 32 字节 AES 密钥，来自环境变量 ENCRYPTION_KEY。 */
    private String key = "";

    /** 加密算法，默认 AES/CBC/PKCS5Padding。 */
    private String algorithm = "AES/CBC/PKCS5Padding";

    /** IV 长度（字节），默认 16。 */
    private int ivLength = 16;
}
