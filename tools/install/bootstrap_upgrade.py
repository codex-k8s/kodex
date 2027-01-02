"""Явные forward migrations и отдельный same-schema профиль без повторного bootstrap.

prepare не обращается к кластеру. capture выполняет только чтение реального Job/Pod
и schema catalog; этот модуль не запускает миграцию, не удаляет Jobs и не создаёт
поддельный Kubernetes status. Применение остаётся обязанностью operator lifecycle.
"""
import argparse
import copy
import hashlib
import json
import os
from pathlib import Path
import re
import subprocess

import yaml
import bootstrap_completion as completion
import release_materializer
from deployment_profile import require, Rejected, require_web_only_target
from portable_state import State, seal, verify_resource, verify_schemas, normalized_pod

SCHEMA = 'kodex.bootstrap-upgrade/v1'
ORIGIN = 'FORWARD_MIGRATION_UPGRADE'
IMAGE_SCHEMA = 'kodex.bootstrap-upgrade/v2'
IMAGE_ORIGIN = 'SAME_SCHEMA_IMAGE_UPGRADE'
IMAGE_KIND = 'SAME_SCHEMA_IMAGES'
MIGRATION = 'control-plane-migrate'
PRESERVED = tuple(name for name in completion.JOBS if name != MIGRATION)
FORWARD_CONTRACTS = {
    20261105000100: (20261030000100, 'platform-oidc-identity-', 'validPlatformOIDCIdentity'),
    20261106000100: (20261105000100, 'personal-credentials-', 'validPersonalCredentials'),
    20261107000100: (20261106000100, 'jira-create-fields-', 'validJiraCreateFields'),
    20261108000100: (20261107000100, 'authority-proof-counter-', 'validAuthorityProofCounter'),
    20261109000100: (20261108000100, 'integration-resource-policies-', 'validIntegrationResourcePolicies'),
}
WORKFLOW_FILE_PROVENANCE_SCHEMA = 20261121000200
MAINTENANCE_IMAGE_SCHEMA = 20261204000300
OPERATION_APPROVAL_IMAGE_SCHEMA = 20261205000100
GIT_PREVIEW_IMAGE_SCHEMA = 20261205000200
GIT_PREVIEW_PURGE_IMAGE_SCHEMA = 20261205000300
RUNTIME_IMAGE_PREPARATION_SCHEMA = 20261205000400
RUNTIME_IMAGE_PURGE_SCHEMA = 20261206000100
WORKFLOW_CONFLUENCE_IMAGE_SCHEMA = 20261209000100
CHAT_NAVIGATION_IMAGE_SCHEMA = 20261209000300
CHAT_DELIVERY_IMAGE_SCHEMA = 20261209000400
CHAT_RESUME_IMAGE_SCHEMA = 20261209000500
CHAT_PINS_IMAGE_SCHEMA = 20261209000600
WORK_MESSAGE_CANCEL_IMAGE_SCHEMA = 20261209000700
RUNTIME_INSPECTION_IMAGE_SCHEMA = 20261209001000
MODEL_PROBE_IMAGE_SCHEMA = 20261209001100
WORKSPACE_PRE_MAIN_IMAGE_SCHEMA = 20261209001200
RUNTIME_WRITER_ADMISSION_IMAGE_SCHEMA = 20261209001300
WORKFLOW_CALLBACK_FILE_PIN_IMAGE_SCHEMA = 20261209001400
WORKFLOW_QUEUED_INITIAL_STEP_IMAGE_SCHEMA = 20261210000100
WORKSPACE_SNAPSHOT_FAILED_IMAGE_SCHEMA = 20261210000200
ROUTE_REGISTRATION_IMAGE_SCHEMA = 20261214000100
CAPACITY_PAUSE_IMAGE_SCHEMA = 20261217000100
VFS_RESULT_FILES_IMAGE_SCHEMA = 20261217000300
VFS_RESULT_PURGE_IMAGE_SCHEMA = 20261217000400
AGENT_FILE_LIMITS_IMAGE_SCHEMA = 20261218000100
DELIVERY_LIMITS_IMAGE_SCHEMA = 20261218000200
PRIVATE_CHAT_IMAGE_SCHEMA = 20261222000100
ROUTE_DECISION_IMAGE_SCHEMA = 20261222000200
INSTALLATION_BACKUP_IMAGE_SCHEMA = 20261222000300
SKILL_FILE_IMAGE_SCHEMA = 20261222000400
REHEARSAL_IMAGE_SCHEMA = 20261222000500
AVAILABILITY_IMAGE_SCHEMA = 20261222000600
RUN_VISIBILITY_SCHEMA = 20261222000700
PROJECT_FILES_IMAGE_SCHEMA = 20261223000100
PROBE_IMAGE_SCHEMA = 20261224000100
CHAT_SHARING_IMAGE_SCHEMA = 20261224000200
CHAT_OVERVIEW_SCHEMA = 20261228000100
PRIVATE_FILES_SCHEMA = 20261228000200
CHAT_ROOMS_SCHEMA = 20261228000250
SUPPORT_VIEWS_SCHEMA = 20261228000300
CHAT_ROOM_OUTPUTS_SCHEMA = 20261228000400
LOCAL_MODEL_PROVIDERS_SCHEMA = 20261229000100
GATE_PAUSE_SCHEMA = 20261229000200
CHAT_TEXT_REVIEW_SCHEMA = 20261230000100
JIRA_DESCRIPTION_SCHEMA = 20261230000200
CONTINUATION_REVISION_SCHEMA = 20261230000300
WORKFLOW_JOURNAL_EFFECT_SCHEMA = 20261230000400
MODEL_CHOICE_SCHEMA = 20261230000500
GITHUB_REVIEW_URL_SCHEMA = 20261230000600
GIT_WORKSPACE_SCHEMA = 20261230000700
APPLICATION_RELEASE_SCHEMA = 20261230000800
GIT_WORKFLOW_SCHEMA = 20261230000900
AUTOMATIONS_SCHEMA = 20261230001000
GIT_TRANSFER_SCHEMA = 20261230001100
COORDINATOR_RETRY_SCHEMA = 20261230001200
CURRENT_IMAGE_SCHEMA = COORDINATOR_RETRY_SCHEMA
CURRENT_IMAGE_HISTORY_SHA256 = 'a80547ff54ac43b4ec3f57b3d02b1b65a1798c7039d669372cbf8400daacfbff'
CURRENT_IMAGE_CATALOG_SHA256 = {
    'plain': '9cb808c79b08624b184fda71ab49aa3839d7ce98e9656ef41d59cdcbfb08a46d',
    'backup': 'c0156a986873984210ea034c30dce691fb4f32c062aea1b3ae3ca5b50acb52d8',
}
EXACT_CATALOG_PROOFS = {
    MAINTENANCE_IMAGE_SCHEMA: ('1cf5b3afa280cde59a467db23fa36792ef944d76481ba059d053056da8e1f712', {
        'plain': '6ea6b2514ed2bf959871c5323c260680a3fdd9e65ba5a415b8042a78a8a532e5',
        'backup': 'e03dfad4c53c5b12f20bb07e12b3cb09c088b42f7949169aec8232f4897f2f77',
    }),
    OPERATION_APPROVAL_IMAGE_SCHEMA: ('a2f92284bbcc7cb7a5d9c5e38a772ac7d932ffb51ab620149d876f9457087fae', {
        'plain': 'c9d75df944de09118f12952295b3ae51a412328ffb5733f9804f3701ae18263b',
        'backup': 'd3d018c2ab65c6242d76f259d6f6c376df69e0f05cc5066676b172080777cf5e',
    }),
    GIT_PREVIEW_IMAGE_SCHEMA: ('2042f8a936d0fc022ad4e92fe429de7c9ba83e7372d69b8f0bafa1ba9aab2bdf', {
        'plain': '1516a29602169ae8a4e0384eadd169fabdc6df523753a8e092db8b62d70320f3',
        'backup': '3b6ba9ff5f77ea3e1983aab83fb8b5cd9f99473d14bc7364c9eb5f1645171817',
    }),
    GIT_PREVIEW_PURGE_IMAGE_SCHEMA: ('a9b8bad2e3e2750ca96db293e5a1fdfc6ff177cfddc0ccdf7cb0acc42a3ad107', {
        'plain': 'a4f9d3c88f4e6352c8156fde941744de3967a14a2e5ecd54f8db108ce02e11fe',
        'backup': '50fa5879876b9e84fc554e83989acbcfc009941be709744df8d35ba9db7ae481',
    }),
    RUNTIME_IMAGE_PREPARATION_SCHEMA: ('72a0181c0e5a8486cffe10fce25bf2d30803006a8ed9a87acd2e7646a00839ad', {
        'plain': 'e64f6090d9f79f74d821fb01038786d220ef6c3600f1efabdf7d227f987799b6',
        'backup': 'a591133808838167807bed0f81fb8cf6b35d076995d1685410848458b133cc95',
    }),
    RUNTIME_IMAGE_PURGE_SCHEMA: ('7c7d172bf89113f90bd806219ffa0db56d4acee7c22e3a70bb7314221ba03de7', {
        'plain': '3e97f2ee9c424b32c2c883bb6f38400403263adcfe59c31d57cdb20ab821edca',
        'backup': '381d80bbbcfd9d471a0c53316e13fc03cf104b87b62aa73dce56d19c6d1971b6',
    }),
    WORKFLOW_CONFLUENCE_IMAGE_SCHEMA: ('df09293f7246b79738c072226da2d923002eb84d3978dd0098b37b9949dee7f7', {
        'plain': '078bf6396623e523e7a0f5942da3838f1d8956a8a2b297308150b56ffb273785',
        'backup': '61b534bcb1c18fc86708e3fccb5a4d9175f22a2a53475454a93783e368e12180',
    }),
    CHAT_NAVIGATION_IMAGE_SCHEMA: ('15ae9cc43f20928519ad19335384f4aa34a05c16ef7ae5fe41154a222c006cc0', {
        'plain': 'b033cfb1116713d177261e53b8721987b54d799407064bbc0d202a5b54753754',
        'backup': '99c754cf98c22896fc9eac93af63894ab4897d9f4790f9453d64651e38af16ee',
    }),
    CHAT_DELIVERY_IMAGE_SCHEMA: ('cb29a4d7cff0f986261f49049cab54dffa3ed507d423ed224e28b5bce29c69f2', {
        'plain': 'd8317e006ec597309a7b35a8f6b03acee865a6142b42750faabae8496e0a4704',
        'backup': '30e30e0672ec1b6d4a62f185d5178007454816bdacea1df09792759db9f934b6',
    }),
    CHAT_RESUME_IMAGE_SCHEMA: ('111f56b5578f9b62ceafc037dc2410f0c3d9d238829309664495133d76219aef', {
        'plain': '764809537a9e0de5767b359c3b59febbcbc88498fc3eb63a3f073c08152cf355',
        'backup': 'b5b7cf1c153264f84e86ca4b7151927d8939545a1f227ef627f17d6e5fe497ce',
    }),
    CHAT_PINS_IMAGE_SCHEMA: ('5a040d2ddd6c93924e6a946a5542af6c70b0ba910a5262cb5d9f4871ec1f20c9', {
        'plain': '5864f7d8c177ac567031ba10190d58829dfdbc33346a85927476c4c6aec4833c',
        'backup': '1a4d7f632c65cfd71aba1750a9685e77c45774ad591b99f46732aa061358624c',
    }),
    WORK_MESSAGE_CANCEL_IMAGE_SCHEMA: ('4023b2e7266b65c0c58c00be3cf78415b1c36b8a1e2185d5cbf90d2377128592', {
        'plain': 'f7ba7cdc257d560f1befcfca62096ac782633706770a54044b94436800650ebc',
        'backup': '98c80c07c10de09af34be9b5260a9aa4340c82dcf4b8c1e3d975ccd2c51310c4',
    }),
    RUNTIME_INSPECTION_IMAGE_SCHEMA: ('b93e9c32b6fd2796017a3ee546ec1cf0fd706709237e7ad1a9cebd47dd7b4587', {
        'plain': '19e53270ab58c3099db9d010d0c19709f14783697f94cfe7c5599cd7bf836796',
        'backup': 'd31689c5f5a5f2ef26a16b0eaaf2165deefc298dcb8013217544f48907c4b5fa',
    }),
    MODEL_PROBE_IMAGE_SCHEMA: ('71a655139cf4c74fef857c9e67fede11fbefe616cd068a4f0b56157e8e54c5c0', {
        'plain': '4eadf57dd14e9f52d9ee18db6acad4e38c6d66fddb720f4d91d90e88f3f2f3f9',
        'backup': 'd5c5df3f6d548aa1d3717e61ed7c8ca51f00107dda0117f8d727778e3f42ce7b',
    }),
    WORKSPACE_PRE_MAIN_IMAGE_SCHEMA: ('bd977ef5fe1fddf350062230bd9c684ed0b55e8d339771bff2a77275783a0100', {
        'plain': '958a9ebabec38c417ca97acdb955551e7bcf5e71b51ab57030a4c97a75426207',
        'backup': 'b28ac3b1f802e46b90e46fbdcd9d4bbc9a4e055f6e0c12bb4de50f90c4679815',
    }),
    RUNTIME_WRITER_ADMISSION_IMAGE_SCHEMA: ('19b800f51cded075c074dd8fa6d62faa2abb1ca88e5f83d792bd59b8dc821c26', {
        'plain': '49f24ae4168ce398cef8e5ad07450194fd436e3c40986972e27dc825f9238256',
        'backup': 'a67647ea1005aa5e7f4dd026948f3c66beed6f2e0a44bc9f6803ad1c0d79c816',
    }),
    WORKFLOW_CALLBACK_FILE_PIN_IMAGE_SCHEMA: ('08d221b2670ec2f2eea40243d52d9ed371baa5e0969e3de433ae8f494db9b0a0', {
        'plain': 'e5d8765900dbae2f7152401cb963b23239ba5836a5ebe1a66a3873febe59af51',
        'backup': 'df630adfa8ac44ca9beddbb802cce3e3ddcf43092cd0c043d951e37b998a3fbd',
    }),
    WORKFLOW_QUEUED_INITIAL_STEP_IMAGE_SCHEMA: ('b1ef72e012c2a974a8062675c6e3abf518970a2456814cfecc5297279970c98d', {
        'plain': '36e3fb3f6630f4d4b6ed35c25cf6c17bb74d5f8cf8cbb7f7f7d7976fb96ba647',
        'backup': '4e53bd45c4469ce75bae23fafd45ce7ab5fadad31498754daa7dc6277a588a09',
    }),
    WORKSPACE_SNAPSHOT_FAILED_IMAGE_SCHEMA: ('a82002a7cd1a5bf7a51bd1dc14da369fea2cf4f6025f540cdb3d21a042840c03', {
        'plain': 'd8fa065d640f424d4ee5dd410d9ced5ef992322d364806c6a4df93c2eb4ae62b',
        'backup': '9dd6d9dc65c872436568ad9222823f96b0f4033cd2d7d460404ece20ed798665',
    }),
    ROUTE_REGISTRATION_IMAGE_SCHEMA: ('53cb7b1a1682b4c8eedfc524822aa4ddc044aaf48ba0bf008c22883ffc6e9475', {
        'plain': '8eb06631d1b207e2f883c355d82c919fb5b5f08462ab7eb46edbe2783341f437',
        'backup': '4cb5ac9327d855d2b2f8d865f8b8f333f59542967fddb8c2ae8a95c4cbeaa4e0',
    }),
    CAPACITY_PAUSE_IMAGE_SCHEMA: ('eba45e61b25873767de0cdcd74b1a6eec40676a768caa94842d987d504cb305d', {
        'plain': '44652ee8b684fad8a1ac7c38851d8dbbea84edd3998b0efd63579f9f828adeb0',
        'backup': '61125d5f1eff96620ae1db01d4aa0dca9369d1d55b3ee8482a07d327a72e5256',
    }),
    VFS_RESULT_FILES_IMAGE_SCHEMA: ('9db97ac412ea0041cf27e66c3ef1f8c40bf0d8300248bcfcc654018db6cd4704', {
        'plain': '1c6144552f4a71ea7a1edf786b3f210f32a682fc5e6ffc270d8242c8a2fe66bc',
        'backup': 'fc3f77cd7d038dd27efd709bc0e526be164f4a5bf4db64da4aeb409204aa2d26',
    }),
    VFS_RESULT_PURGE_IMAGE_SCHEMA: ('d3f16b55b5eb3750c85f70b978c03abd33b540573034dc456823db53c3c6190f', {
        'plain': '19d3c7442fa28e6e1015a540871ccadb693aba0de0b47bd14df329a98c950236',
        'backup': '848980c42eb1548704ee63b86d75e3243bca37ecc3b7f1c69367ad0dd7d93c93',
    }),
    AGENT_FILE_LIMITS_IMAGE_SCHEMA: ('fc138b51de973a6f786cb754836ea7f8754fc3d001720a27c4a49900bc3391fe', {
        'plain': 'e169d1d620182df16e810256ee80d986229fda6ee1226b436322ef13ed812be4',
        'backup': '0efff7ed48e13951ac97418aa368ea3a2630eef5915eaf3609effa92c7e0268f',
    }),
    DELIVERY_LIMITS_IMAGE_SCHEMA: ('c09ea3697d671ee9cf06c3ff722616ba6c52cd8f2223a13fbb2e2b35a17bfd33', {
        'plain': '2c5e5cc3e02ed6019703bc96d7997c53df8816b09b17cf548b8f5b44cbbe50c1',
        'backup': '403d0711de1ca880dfed7d579c88e049aa4d0c5a55eb43c4a67811f285f9eb5f',
    }),
    PRIVATE_CHAT_IMAGE_SCHEMA: ('e86e1a70430c8b85edc28d8e20e5c1296decf63d2b95d77e2d8774dd8b0df784', {
        'plain': '859b5f7826dced621a9761886692e2b6c5040b888b45c90b8199272fb55f2e38',
        'backup': '7b20966e061b81f7c4e9da53acb52aa2ff6455917f6c8a3a1e712b49a2328c62',
    }),
    ROUTE_DECISION_IMAGE_SCHEMA: ('0ea97826b4b717273438b16326e5b93df73bbc0191b291eb17dd34b41df0c9f3', {
        'plain': '9a96d9460f6e9f5dde42c4798a237ddaa2f424ae6bd5a9a9af6c9dafca3a86e0',
        'backup': '21ccccadb2f43e64908490b2a5bc203c07575b3808452f4311f95f4d560b8e1e',
    }),
    INSTALLATION_BACKUP_IMAGE_SCHEMA: ('a0c4f4e4b50d60b4a0d9578a25eb292e760caa7f395e360c37d2d682b6cfe044', {
        'plain': 'd4fa57e887b3d8d8409c1bf029f8a685604055c1a006413f86597db031b9a4c9',
        'backup': 'c690ccd6b9485511b550d818ee210893bdb1ada83d5ca2333cfc1ad757f0d475',
    }),
    SKILL_FILE_IMAGE_SCHEMA: ('9f972a3903aee956392a8edb883b42615f56e32ac4c1eaa5ebc9a5872914b83b', {
        'plain': '6a66c73976b03d6ef36aebbd6daf277ae9bb5187d893d06d2e0b41729acad676',
        'backup': '3c35e92ce3041ac637c814a4577563195149ee9d568c4f5f1f75b5eb5b038da3',
    }),
    REHEARSAL_IMAGE_SCHEMA: ('f7cbf25681409173f12f8703cd17afd3a90141ae8344a0653bc39521e0bb6675', {
        'plain': '38794326e118beded05199443d9535d9e27cd3cafaea22cd0c18c26ce6e097b3',
        'backup': 'd9ee74e1ff68bf92707d3a6e16b39e1ff531b62800fa38c6f87c4ee625428634',
    }),
    AVAILABILITY_IMAGE_SCHEMA: ('4780b0a2461fccedbfe3766575d15e036f6bbf400af0d77c423277657a28cf2c', {
        'plain': '3d29247f55bd8f16f6e904587348121bb9589e286c6c494781395bbd23b7d7a9',
        'backup': '6fb6c80cae247c7756d78dc0cd102e5babda904db53cea23581e915c3203a2b2',
    }),
    RUN_VISIBILITY_SCHEMA: ('1032b5a755b7142fa265771fdc4d57c0798acdfb3e1bd93433fda60e9a5a5fca', {
        'plain': '89293244b67735b799e5c15af3d5bcecfd0ba59581511546f08bdb0884094330',
        'backup': '5b9e11dcf6bbc06b785c58f1c47852a79b2f92e6f343a79157711b90c4c5042b',
    }),
    PROJECT_FILES_IMAGE_SCHEMA: ('55c6ca682a19e50469b072ff671b9d4cf291672018b0a66e11251e7fb9f65205', {
        'plain': '5917777fe560f19e9188efffb1795612ecc991ba86beb90f6ee5d56555856264',
        'backup': '235e13fdba5db4999fcfc308c1198b4dea902ea22ad22954b6b2cde4cdc55104',
    }),
    PROBE_IMAGE_SCHEMA: ('7b22fe680dfd91b426ac173cb787302f5fdec06742d38634ac6725da6c79b724', {
        'plain': '416ef401569456d3da9621b46c805781408416af0d63ff9e9ee2f3b62d93ff21',
        'backup': '3fe66b69dd2b6097353d091754d9ec437f18cd69de9988bdc90dec316a981759',
    }),
    CHAT_SHARING_IMAGE_SCHEMA: ('10481b1dd6edbfe684b3b8b5c1e9be24873e0f313096a8ed339e896821ab1cde', {
        'plain': '8247cf306e74306025f901ca7731177f4b3efd9a14ee4b3c27b1f5033227f5b1',
        'backup': 'a3959cc5dccbaf57b1c5348ab78af4b9cc17830db7ba7da425367b37efb9c104',
    }),
    CHAT_OVERVIEW_SCHEMA: ('448f2f690fc326eda37093832f826d23e05701ddf3be9d8845eb2c323a9f5144', {
        'plain': '8247cf306e74306025f901ca7731177f4b3efd9a14ee4b3c27b1f5033227f5b1',
        'backup': 'a3959cc5dccbaf57b1c5348ab78af4b9cc17830db7ba7da425367b37efb9c104',
    }),
    PRIVATE_FILES_SCHEMA: ('54d919f04209f1d3a7d40345c44d5c1395b3e20cba52a64585e1ddba892ab08d', {
        'plain': 'e77703886a2c4b8c26bd81606a396a85a717be2d0ff728b4fcfcbbdb2a9804a7',
        'backup': '7ddcbc9e2302c56340774f7743c3fbd59b15094832caa19cf2884e0236c2ea6e',
    }),
    CHAT_ROOMS_SCHEMA: ('51a54213cc49f8783a64341bccf4b389e953aa2c023dd98e1cc9283aec8a26e8', {
        'plain': 'c2ba7569094e4441a3f495b38a1f5229c50acc5013bace0effe9e460e94c8e3a',
        'backup': '20c7fd57e8888b51a81c99dfec3c9c621da246a4cd8842b3bc7e76fa3eed5379',
    }),
    SUPPORT_VIEWS_SCHEMA: ('003bd4a1703f341f472c852c475933153244061458daab946a6adeceb63c8060', {
        'plain': '5bb0df411296414b183a85c99ea1490d0527397b8a5d2a042be1568be16c1310',
        'backup': '294a129a2c052d970f8193fdf3418f566c004f74e1e7641d5f8ddb251d1da505',
    }),
    CHAT_ROOM_OUTPUTS_SCHEMA: ('9c42205b272b637f6e412769557f071b95a5811b20fb0c35b7fcd3dec05d007b', {
        'plain': '1f1dc5fbd7b2f0f60461c96cf0d370c6d81490f75de092c22f2ebe8bf0e6ac46',
        'backup': '05934f845f77f4b8b29d21e12f483e58289db7b044e6e6fec5705ec98fc7b132',
    }),
    LOCAL_MODEL_PROVIDERS_SCHEMA: ('541025c63809b9f9830f58514bcfcc032d4e55470097624210d0966d029062d0', {
        'plain': '0fa68f57b553d23ed82dfb7d47295aa099cae3229ece475f48ef97f9b1043c17',
        'backup': '6cff16a38bde6ada2fe0e4e3b2981174700b29bec04f8058184cbd9d5a5a1d26',
    }),
    GATE_PAUSE_SCHEMA: ('c5bab1c53d3814b718fcbfb7befd86b7b596a508af94b13c282addb3622c5c92', {
        'plain': 'ad66e8b350d9541312f6a412856232ce085438e591462e464342fe42cd05e3b9',
        'backup': '233799add64ed07e965fd64a7b4712ac760eba6885964ea3f5ef7a66e2a4d722',
    }),
    CHAT_TEXT_REVIEW_SCHEMA: ('e82f1ac71f5cfc75f13b40f92952265e70894f344611f0d78a88b72f4a158013', {
        'plain': '414d39eb78fb3962b91dad77dbf9f6fc3008147926acdee1cd68ac4fc7c4dc29',
        'backup': 'f8b2601107a9a73907a6a53644a342489d72c898549a370abf3fe29f3fc24d18',
    }),
    JIRA_DESCRIPTION_SCHEMA: ('5fc5291fc977ec37b62980ec2b5bd4fe83819668784496c9c42ccd8f52c77aab', {
        'plain': '5a37923d484fc73cb7950fb3392185a767912d82470fb9888ffe7abeac7171fb',
        'backup': 'd4ca50e1d699cb0aeef4c04c8ad4fe00822a6a7c2d9ae82cfe8007adc5fcf624',
    }),
    CONTINUATION_REVISION_SCHEMA: ('420b26cf55e6d7a05fecf53c63f9f307c82ffccc67f3e733af86f266a3218bba', {
        'plain': '814c0a5c7f2e5e314b2994a6f2e5b6e026c9ddc8545d65db9b73ba351ce47e46',
        'backup': 'e9abbde12a2b78b23c98e1b5aeb543057ba37b2fc6406b78e5f989d533d07a8d',
    }),
    WORKFLOW_JOURNAL_EFFECT_SCHEMA: ('b7c335d078ee6cef4e0bd8f7193510d9ffd61e318316ee3e4922739b207a47f6', {
        'plain': 'b535a93e348dbb3117f50a4ec18938ddfaf216df4f06ff3a7c4e83ead421f992',
        'backup': 'ec3ead5db7767e48a0cd84e92084c9734b10a456eeeb55575d7b2a83511a55f2',
    }),
    MODEL_CHOICE_SCHEMA: ('0e46a6e4b0b2acf54403f97b14ed1234bffae02cd40783881e5997dd52081814', {
        'plain': '70f6df579842f27ea4d34b35dbc18e2270dc7d7d93c959c1676c91af20a2cb25',
        'backup': '12aca01897c73a6863837d00a53061be3431c458993a10ef0f8ee85dc34fd3c4',
    }),
    GITHUB_REVIEW_URL_SCHEMA: ('bded9dddc2b059cb01c30e0fa902fce22a0bfaee4d5df6e44fa2ccec71cd4c6e', {
        'plain': '9cd16e37d83e24d8701d3c867d16275d5206e4bc33178c9aa79cfd7122924748',
        'backup': 'c9bc7aca436d9e7cd6636d103fcf9a8d0f4d23579956a1b1e91a126350367f8e',
    }),
    GIT_WORKSPACE_SCHEMA: ('15f7a28c56f5579e496918f385c2fd82e2205b1e77b9fd75ae258344a4142a0b', {
        'plain': '621503f94007b132bc39e88fcd9c99a075285d3c78daa0889af9113d73c0f72c',
        'backup': '41011e120f6571877df2220c3906dd3a512f9a551f7a7c43bb91c58562e224f2',
    }),
    APPLICATION_RELEASE_SCHEMA: ('a3eff7ca4f6d866dc02210527540c7c7ae8d70d357982b3fa4d1882959c0be88', {
        'plain': '33f27151f3d8d10194f9592be58ae19a1bb7af4d3bed7a5e5d71ebe4930715d0',
        'backup': '8f735b5a7f48050b49a6b6ce7b6b28beca3adf6824baac567879422c6595efa1',
    }),
    GIT_WORKFLOW_SCHEMA: ('67e0db599ba4af6969b19a9dca30cf3f26d99d88fdeb4b105f4c020cd579f2eb', {
        'plain': 'fee9b8bf73863f0cd09cccd4efa4c18b01bfac384f574520d474efb5dcf375de',
        'backup': 'c7bdadbc8f2414fda26fde5caf96c5d9b7e9d216c9bfe0ecd902fceffae21435',
    }),
    AUTOMATIONS_SCHEMA: ('179f653f79dc7a8192c44300092e8088434326810f89d075e51ae5d0ac4902e4', {
        'plain': 'e80091910f643416caf56c90874ae76b03e2de8ca8176b90593abff321906fde',
        'backup': '2e2efe242bf307868b64dc367d12247262f830851a87d0585ae0e2d55b893f96',
    }),
    GIT_TRANSFER_SCHEMA: ('1c690741029115a764a4ddcf409750885d0d268fe7205a86f334fc30735da4e5', {
        'plain': '623a1d7bd544c496c647ecee5eb567323b0bc3d6eed6bf27b92641de49cce07a',
        'backup': 'e9a44d8986b7a83cef1dd33efc691c11c7e42023d5cad19bde1396c24b84e5e5',
    }),
    COORDINATOR_RETRY_SCHEMA: (CURRENT_IMAGE_HISTORY_SHA256, CURRENT_IMAGE_CATALOG_SHA256),
}
EXACT_CATALOG_FORWARD = {
    OPERATION_APPROVAL_IMAGE_SCHEMA: (MAINTENANCE_IMAGE_SCHEMA,),
    GIT_PREVIEW_IMAGE_SCHEMA: (OPERATION_APPROVAL_IMAGE_SCHEMA,),
    GIT_PREVIEW_PURGE_IMAGE_SCHEMA: (GIT_PREVIEW_IMAGE_SCHEMA,),
    RUNTIME_IMAGE_PREPARATION_SCHEMA: (GIT_PREVIEW_PURGE_IMAGE_SCHEMA,),
    RUNTIME_IMAGE_PURGE_SCHEMA: (RUNTIME_IMAGE_PREPARATION_SCHEMA,),
    WORKFLOW_CONFLUENCE_IMAGE_SCHEMA: (RUNTIME_IMAGE_PURGE_SCHEMA,),
    CHAT_NAVIGATION_IMAGE_SCHEMA: (RUNTIME_IMAGE_PURGE_SCHEMA, WORKFLOW_CONFLUENCE_IMAGE_SCHEMA),
    CHAT_DELIVERY_IMAGE_SCHEMA: (RUNTIME_IMAGE_PURGE_SCHEMA, WORKFLOW_CONFLUENCE_IMAGE_SCHEMA),
    CHAT_RESUME_IMAGE_SCHEMA: (RUNTIME_IMAGE_PURGE_SCHEMA, WORKFLOW_CONFLUENCE_IMAGE_SCHEMA),
    CHAT_PINS_IMAGE_SCHEMA: (RUNTIME_IMAGE_PURGE_SCHEMA, WORKFLOW_CONFLUENCE_IMAGE_SCHEMA),
    WORK_MESSAGE_CANCEL_IMAGE_SCHEMA: (RUNTIME_IMAGE_PURGE_SCHEMA, WORKFLOW_CONFLUENCE_IMAGE_SCHEMA, CHAT_PINS_IMAGE_SCHEMA),
    RUNTIME_INSPECTION_IMAGE_SCHEMA: (RUNTIME_IMAGE_PURGE_SCHEMA, WORKFLOW_CONFLUENCE_IMAGE_SCHEMA, CHAT_PINS_IMAGE_SCHEMA,
                                      WORK_MESSAGE_CANCEL_IMAGE_SCHEMA),
    MODEL_PROBE_IMAGE_SCHEMA: (RUNTIME_IMAGE_PURGE_SCHEMA, WORKFLOW_CONFLUENCE_IMAGE_SCHEMA, CHAT_PINS_IMAGE_SCHEMA,
                               WORK_MESSAGE_CANCEL_IMAGE_SCHEMA, RUNTIME_INSPECTION_IMAGE_SCHEMA),
    WORKSPACE_PRE_MAIN_IMAGE_SCHEMA: (RUNTIME_IMAGE_PURGE_SCHEMA, WORKFLOW_CONFLUENCE_IMAGE_SCHEMA, CHAT_PINS_IMAGE_SCHEMA,
                                      WORK_MESSAGE_CANCEL_IMAGE_SCHEMA, RUNTIME_INSPECTION_IMAGE_SCHEMA, MODEL_PROBE_IMAGE_SCHEMA),
    RUNTIME_WRITER_ADMISSION_IMAGE_SCHEMA: (RUNTIME_IMAGE_PURGE_SCHEMA, WORKFLOW_CONFLUENCE_IMAGE_SCHEMA, CHAT_PINS_IMAGE_SCHEMA,
                                            WORK_MESSAGE_CANCEL_IMAGE_SCHEMA, RUNTIME_INSPECTION_IMAGE_SCHEMA, MODEL_PROBE_IMAGE_SCHEMA,
                                            WORKSPACE_PRE_MAIN_IMAGE_SCHEMA),
    WORKFLOW_CALLBACK_FILE_PIN_IMAGE_SCHEMA: (RUNTIME_IMAGE_PURGE_SCHEMA, WORKFLOW_CONFLUENCE_IMAGE_SCHEMA, CHAT_PINS_IMAGE_SCHEMA,
                                             WORK_MESSAGE_CANCEL_IMAGE_SCHEMA, RUNTIME_INSPECTION_IMAGE_SCHEMA, MODEL_PROBE_IMAGE_SCHEMA,
                                             WORKSPACE_PRE_MAIN_IMAGE_SCHEMA, RUNTIME_WRITER_ADMISSION_IMAGE_SCHEMA),
    WORKFLOW_QUEUED_INITIAL_STEP_IMAGE_SCHEMA: (RUNTIME_IMAGE_PURGE_SCHEMA, WORKFLOW_CONFLUENCE_IMAGE_SCHEMA,
                                               CHAT_PINS_IMAGE_SCHEMA, WORK_MESSAGE_CANCEL_IMAGE_SCHEMA,
                                               RUNTIME_INSPECTION_IMAGE_SCHEMA, MODEL_PROBE_IMAGE_SCHEMA,
                                               WORKSPACE_PRE_MAIN_IMAGE_SCHEMA, RUNTIME_WRITER_ADMISSION_IMAGE_SCHEMA,
                                               WORKFLOW_CALLBACK_FILE_PIN_IMAGE_SCHEMA),
    WORKSPACE_SNAPSHOT_FAILED_IMAGE_SCHEMA: (
        RUNTIME_IMAGE_PURGE_SCHEMA, WORKFLOW_CONFLUENCE_IMAGE_SCHEMA, CHAT_PINS_IMAGE_SCHEMA,
        WORK_MESSAGE_CANCEL_IMAGE_SCHEMA, RUNTIME_INSPECTION_IMAGE_SCHEMA, MODEL_PROBE_IMAGE_SCHEMA,
        WORKSPACE_PRE_MAIN_IMAGE_SCHEMA, RUNTIME_WRITER_ADMISSION_IMAGE_SCHEMA,
        WORKFLOW_CALLBACK_FILE_PIN_IMAGE_SCHEMA, WORKFLOW_QUEUED_INITIAL_STEP_IMAGE_SCHEMA,
    ),
    ROUTE_REGISTRATION_IMAGE_SCHEMA: (WORKSPACE_SNAPSHOT_FAILED_IMAGE_SCHEMA,),
    CAPACITY_PAUSE_IMAGE_SCHEMA: (ROUTE_REGISTRATION_IMAGE_SCHEMA,),
    VFS_RESULT_FILES_IMAGE_SCHEMA: (CAPACITY_PAUSE_IMAGE_SCHEMA,),
    VFS_RESULT_PURGE_IMAGE_SCHEMA: (VFS_RESULT_FILES_IMAGE_SCHEMA,),
    AGENT_FILE_LIMITS_IMAGE_SCHEMA: (VFS_RESULT_PURGE_IMAGE_SCHEMA,),
    DELIVERY_LIMITS_IMAGE_SCHEMA: (AGENT_FILE_LIMITS_IMAGE_SCHEMA,),
    PRIVATE_CHAT_IMAGE_SCHEMA: (DELIVERY_LIMITS_IMAGE_SCHEMA,),
    ROUTE_DECISION_IMAGE_SCHEMA: (PRIVATE_CHAT_IMAGE_SCHEMA,),
    INSTALLATION_BACKUP_IMAGE_SCHEMA: (ROUTE_DECISION_IMAGE_SCHEMA,),
    SKILL_FILE_IMAGE_SCHEMA: (INSTALLATION_BACKUP_IMAGE_SCHEMA,),
    REHEARSAL_IMAGE_SCHEMA: (SKILL_FILE_IMAGE_SCHEMA,),
    AVAILABILITY_IMAGE_SCHEMA: (REHEARSAL_IMAGE_SCHEMA,),
    RUN_VISIBILITY_SCHEMA: (AVAILABILITY_IMAGE_SCHEMA,),
    PROJECT_FILES_IMAGE_SCHEMA: (RUN_VISIBILITY_SCHEMA,),
    PROBE_IMAGE_SCHEMA: (PROJECT_FILES_IMAGE_SCHEMA,),
    CHAT_SHARING_IMAGE_SCHEMA: (PROBE_IMAGE_SCHEMA,),
    CHAT_OVERVIEW_SCHEMA: (CHAT_SHARING_IMAGE_SCHEMA,),
    PRIVATE_FILES_SCHEMA: (CHAT_OVERVIEW_SCHEMA,),
    CHAT_ROOMS_SCHEMA: (PRIVATE_FILES_SCHEMA,),
    SUPPORT_VIEWS_SCHEMA: (CHAT_ROOMS_SCHEMA,),
    CHAT_ROOM_OUTPUTS_SCHEMA: (SUPPORT_VIEWS_SCHEMA,),
    LOCAL_MODEL_PROVIDERS_SCHEMA: (CHAT_ROOM_OUTPUTS_SCHEMA,),
    GATE_PAUSE_SCHEMA: (LOCAL_MODEL_PROVIDERS_SCHEMA,),
    CHAT_TEXT_REVIEW_SCHEMA: (GATE_PAUSE_SCHEMA,),
    JIRA_DESCRIPTION_SCHEMA: (CHAT_TEXT_REVIEW_SCHEMA,),
    CONTINUATION_REVISION_SCHEMA: (JIRA_DESCRIPTION_SCHEMA,),
    WORKFLOW_JOURNAL_EFFECT_SCHEMA: (CONTINUATION_REVISION_SCHEMA,),
    MODEL_CHOICE_SCHEMA: (WORKFLOW_JOURNAL_EFFECT_SCHEMA,),
    GITHUB_REVIEW_URL_SCHEMA: (MODEL_CHOICE_SCHEMA,),
    GIT_WORKSPACE_SCHEMA: (GITHUB_REVIEW_URL_SCHEMA,),
    APPLICATION_RELEASE_SCHEMA: (GIT_WORKSPACE_SCHEMA,),
    GIT_WORKFLOW_SCHEMA: (APPLICATION_RELEASE_SCHEMA,),
    AUTOMATIONS_SCHEMA: (GIT_WORKFLOW_SCHEMA,),
    GIT_TRANSFER_SCHEMA: (AUTOMATIONS_SCHEMA,),
    COORDINATOR_RETRY_SCHEMA: (GIT_TRANSFER_SCHEMA,),
}


def combined_predecessor(target):
    """Внутри одного выпуска подтверждаем каждую миграцию и точную непрерывную цепочку."""
    rooms = (CHAT_SHARING_IMAGE_SCHEMA, CHAT_OVERVIEW_SCHEMA, PRIVATE_FILES_SCHEMA, CHAT_ROOMS_SCHEMA, SUPPORT_VIEWS_SCHEMA)
    review = (LOCAL_MODEL_PROVIDERS_SCHEMA, GATE_PAUSE_SCHEMA, CHAT_TEXT_REVIEW_SCHEMA)
    jira = (*review, JIRA_DESCRIPTION_SCHEMA)
    continuation = (*jira, CONTINUATION_REVISION_SCHEMA)
    chain = {
        COORDINATOR_RETRY_SCHEMA: (GITHUB_REVIEW_URL_SCHEMA, GIT_WORKSPACE_SCHEMA, APPLICATION_RELEASE_SCHEMA, GIT_WORKFLOW_SCHEMA, AUTOMATIONS_SCHEMA, GIT_TRANSFER_SCHEMA, COORDINATOR_RETRY_SCHEMA),
        GIT_TRANSFER_SCHEMA: (GITHUB_REVIEW_URL_SCHEMA, GIT_WORKSPACE_SCHEMA, APPLICATION_RELEASE_SCHEMA, GIT_WORKFLOW_SCHEMA, AUTOMATIONS_SCHEMA, GIT_TRANSFER_SCHEMA),
        AUTOMATIONS_SCHEMA: (GITHUB_REVIEW_URL_SCHEMA, GIT_WORKSPACE_SCHEMA, APPLICATION_RELEASE_SCHEMA, GIT_WORKFLOW_SCHEMA, AUTOMATIONS_SCHEMA),
        GIT_WORKFLOW_SCHEMA: (GITHUB_REVIEW_URL_SCHEMA, GIT_WORKSPACE_SCHEMA, APPLICATION_RELEASE_SCHEMA, GIT_WORKFLOW_SCHEMA),
        APPLICATION_RELEASE_SCHEMA: (GITHUB_REVIEW_URL_SCHEMA, GIT_WORKSPACE_SCHEMA, APPLICATION_RELEASE_SCHEMA),
        CHAT_SHARING_IMAGE_SCHEMA: (PROJECT_FILES_IMAGE_SCHEMA, PROBE_IMAGE_SCHEMA, CHAT_SHARING_IMAGE_SCHEMA),
        SUPPORT_VIEWS_SCHEMA: rooms,
        CHAT_TEXT_REVIEW_SCHEMA: review,
        JIRA_DESCRIPTION_SCHEMA: jira,
        CONTINUATION_REVISION_SCHEMA: continuation,
        WORKFLOW_JOURNAL_EFFECT_SCHEMA: (*continuation, WORKFLOW_JOURNAL_EFFECT_SCHEMA),
        CHAT_ROOM_OUTPUTS_SCHEMA: (*rooms, CHAT_ROOM_OUTPUTS_SCHEMA),
        LOCAL_MODEL_PROVIDERS_SCHEMA: (*rooms, CHAT_ROOM_OUTPUTS_SCHEMA, LOCAL_MODEL_PROVIDERS_SCHEMA),
    }.get(target)
    if (chain and all(version in EXACT_CATALOG_PROOFS for version in chain)
            and all(EXACT_CATALOG_FORWARD.get(after) == (before,) for before, after in zip(chain, chain[1:]))):
        return chain[0]
    return None


def sha(raw):
    """Закрепляет точные bytes input/output без чтения environment или credential backend."""
    return hashlib.sha256(raw).hexdigest()


def validate(profile):
    """Закрывает отдельные forward и same-schema contracts на exact render/source и известную схему."""
    fields = {'schema', 'managed_by', 'previous_render_sha256', 'target_render_sha256',
              'previous_source_sha', 'target_source_sha', 'from_schema_heads', 'to_schema_heads', 'schema_profile'}
    require(isinstance(profile, dict), 'UPGRADE_PROFILE_REJECTED')
    image_only = profile.get('schema') == IMAGE_SCHEMA
    if image_only: fields.add('upgrade_kind')
    require(set(profile) == fields and profile['schema'] in (SCHEMA, IMAGE_SCHEMA) and
            profile['managed_by'] == 'git' and profile['schema_profile'] in ('plain', 'backup'), 'UPGRADE_PROFILE_REJECTED')
    require(not image_only or profile['upgrade_kind'] == IMAGE_KIND, 'UPGRADE_KIND_REJECTED')
    for field in ('previous_render_sha256', 'target_render_sha256', 'previous_source_sha', 'target_source_sha'):
        length = 40 if field.endswith('_sha') else 64
        require(completion.hex_value(profile[field], length) and profile[field] != '0' * length, 'UPGRADE_PIN_REJECTED')
    require(profile['previous_source_sha'] != profile['target_source_sha'], 'UPGRADE_SOURCE_UNCHANGED')
    before, after = profile['from_schema_heads'], profile['to_schema_heads']
    keys = {'control-plane', 'internal-rpc-authority', 'email-bridge'}
    require(isinstance(before, dict) and isinstance(after, dict) and set(before) == set(after) == keys and
            all(type(v) is int and v > 0 for heads in (before, after) for v in heads.values()), 'UPGRADE_SCHEMA_PINS_REJECTED')
    target = after['control-plane']
    contract = FORWARD_CONTRACTS.get(target)
    if image_only:
        composed_backup = target == WORKFLOW_FILE_PROVENANCE_SCHEMA and profile['schema_profile'] == 'backup'
        require((contract is not None or composed_backup or target in EXACT_CATALOG_PROOFS) and before == after,
                'UPGRADE_SCHEMA_PATH_REJECTED')
    else:
        # Для одиночной миграции по каталогу также нужны оба эталона до подготовки манифеста.
        if contract is None:
            require(before['control-plane'] in EXACT_CATALOG_PROOFS and target in EXACT_CATALOG_PROOFS,
                    'UPGRADE_SCHEMA_PATH_REJECTED')
        predecessors = (contract[0],) if contract is not None else EXACT_CATALOG_FORWARD.get(target, ())
        combined = combined_predecessor(target) if contract is None else None
        require((before['control-plane'] in predecessors or before['control-plane'] == combined) and
                all(before[key] == after[key] for key in keys - {'control-plane'}), 'UPGRADE_SCHEMA_PATH_REJECTED')
    return copy.deepcopy(profile)


def installation(resources):
    """Читает единственный namespaced deployment profile; caller payload не выбирает cluster или tenant."""
    rows = [r for r in resources if r.get('kind') == 'ConfigMap' and
            r.get('metadata', {}).get('namespace') == 'kodex-system' and r['metadata'].get('name') == 'kodex-installation-profile']
    require(len(rows) == 1, 'UPGRADE_INSTALLATION_PROFILE_REQUIRED')
    return rows[0]['data']


def without_images(job):
    """Разрешает для уже исполненного bootstrap только различие в immutable executable image."""
    value = copy.deepcopy(job)
    for field in ('containers', 'initContainers'):
        for container in value['spec']['template']['spec'].get(field, []):
            container.pop('image', None)
    return value


def migration_contract(job):
    """Capture не принимает check/произвольную команду вместо единственного штатного forward-up."""
    spec = job['spec']; pod = spec['template']['spec']; containers = pod.get('containers', [])
    require(spec.get('backoffLimit') == 0 and spec.get('activeDeadlineSeconds') == 300 and
            spec.get('parallelism', 1) == 1 and spec.get('completions', 1) == 1 and
            not any(k in spec for k in ('successPolicy', 'podFailurePolicy', 'manualSelector')) and
            pod.get('serviceAccountName') == 'control-plane-migrator' and pod.get('automountServiceAccountToken') is False and
            pod.get('restartPolicy') == 'Never' and len(containers) == 1, 'UPGRADE_MIGRATION_CONTRACT_REJECTED')
    container = containers[0]
    environment = [{'name': 'CONTROL_PLANE_POSTGRES_ADMIN_DSN_FILE',
                    'value': '/var/run/secrets/kodex/control-plane/postgres-migration/dsn'}]
    environments = (environment, environment + [{'name': 'OTEL_SDK_DISABLED', 'value': 'true'}])
    require(container.get('name') == 'migrate' and container.get('command') == ['/usr/local/bin/control-plane-cli'] and
            container.get('args') == ['up'] and container.get('env') in environments and not container.get('envFrom') and
            re.fullmatch(r'[^\s@]+@sha256:[a-f0-9]{64}', container.get('image', '')),
            'UPGRADE_MIGRATION_COMMAND_REJECTED')


def immutable_job(job):
    """Сохранение исторического effect не разрешает mutable либо незаполненные executable refs."""
    pod = job['spec']['template']['spec']
    for container in pod.get('containers', []) + pod.get('initContainers', []):
        image = container.get('image', '')
        require(re.fullmatch(r'[^\s@]+@sha256:[a-f0-9]{64}', image) and not image.endswith('0' * 64),
                'UPGRADE_IMMUTABLE_BOOTSTRAP_IMAGE_REQUIRED')


def decode_render(raw):
    """Читает bounded render; Secret seeds исключены, как в штатном apply, и никогда не переносятся в upgrade."""
    require(0 < len(raw) <= 8 << 20, 'UPGRADE_RENDER_SIZE_REJECTED')
    resources = [r for r in yaml.safe_load_all(raw) if r is not None]
    require(0 < len(resources) <= 2000 and all(isinstance(r, dict) for r in resources),
            'UPGRADE_RENDER_REJECTED')
    return [r for r in resources if r.get('kind') != 'Secret']


def render_bytes(resources):
    """Материализует подготовленный render в том же порядке, который проверяется перед apply."""
    return yaml.safe_dump_all(resources, sort_keys=False).encode()


def prepare(previous_raw, target_raw, profile):
    """Сохраняет четыре effects для forward или все пять для same-schema; режимы не смешиваются."""
    profile = validate(profile)
    require(sha(previous_raw) == profile['previous_render_sha256'] and sha(target_raw) == profile['target_render_sha256'],
            'UPGRADE_RENDER_PIN_MISMATCH')
    previous, target = decode_render(previous_raw), decode_render(target_raw)
    require_web_only_target(previous)
    require_web_only_target(target)
    for resources, source, heads in ((previous, profile['previous_source_sha'], profile['from_schema_heads']),
                                     (target, profile['target_source_sha'], profile['to_schema_heads'])):
        data = installation(resources)
        require(data.get('source.sha') == source and json.loads(data['schema-heads.json']) == heads,
                'UPGRADE_INSTALLATION_PIN_MISMATCH')
    old, new = completion.desired_jobs(previous), completion.desired_jobs(target)
    release_materializer.resolve(previous)
    image_only = profile['schema'] == IMAGE_SCHEMA
    for job in [*old.values(), *new.values()]: immutable_job(job)
    if not image_only:
        require(completion.fingerprint(old[MIGRATION]) != completion.fingerprint(new[MIGRATION]), 'UPGRADE_NEW_MIGRATION_REQUIRED')
    old_migration, new_migration = without_images(old[MIGRATION]), without_images(new[MIGRATION])
    for job in (old_migration, new_migration):
        require(type(job['spec'].get('backoffLimit')) is int and job['spec']['backoffLimit'] in (0, 2),
                'UPGRADE_MIGRATION_CONTRACT_REJECTED')
        job['spec']['backoffLimit'] = 0
    require(old_migration == new_migration, 'UPGRADE_MIGRATION_EFFECT_CHANGED')
    for name in PRESERVED:
        require(without_images(old[name]) == without_images(new[name]), 'UPGRADE_BOOTSTRAP_EFFECT_CHANGED')
    result = copy.deepcopy(target)
    for index, resource in enumerate(result):
        if resource.get('kind') == 'Job' and resource['metadata']['name'] in (completion.JOBS if image_only else PRESERVED):
            result[index] = copy.deepcopy(old[resource['metadata']['name']])
        elif resource.get('kind') == 'Job' and resource['metadata']['name'] == MIGRATION:
            resource['spec']['backoffLimit'] = 0
            migration_contract(resource)
    # Прежний Job сохраняется и после смены схемы. Новый выпуск получает собственное имя и скрипт.
    release_materializer.version(result)
    require(not any(r.get('kind') == 'ConfigMap' and r['metadata']['name'].startswith('kodex-bootstrap-upgrade-') for r in result),
            'UPGRADE_PROFILE_COLLISION')
    raw = json.dumps(profile, sort_keys=True, separators=(',', ':')).encode()
    result.append({'apiVersion': 'v1', 'kind': 'ConfigMap', 'metadata': {
        'name': 'kodex-bootstrap-upgrade-' + sha(raw)[:24], 'namespace': 'kodex-system',
        'labels': {'app.kubernetes.io/part-of': 'kodex'}, 'annotations': {'kodex.dev/bootstrap-upgrade-sha256': sha(raw)}},
        'immutable': True, 'data': {'profile.json': raw.decode()}})
    return result


def render_profile(resources):
    """Проверяет immutable profile materialization до доверия operator receipt."""
    rows = [r for r in resources if r.get('kind') == 'ConfigMap' and
            r.get('metadata', {}).get('namespace') == 'kodex-system' and r['metadata']['name'].startswith('kodex-bootstrap-upgrade-')]
    require(len(rows) == 1, 'UPGRADE_PROFILE_REQUIRED')
    resource = rows[0]
    raw = resource['data']['profile.json'].encode()
    profile = validate(json.loads(raw, object_pairs_hook=completion.unique_object))
    require(resource.get('immutable') is True and resource['metadata']['name'] == 'kodex-bootstrap-upgrade-' + sha(raw)[:24] and
            resource['metadata'].get('annotations', {}).get('kodex.dev/bootstrap-upgrade-sha256') == sha(raw), 'UPGRADE_PROFILE_DRIFT')
    data = installation(resources)
    require(data['source.sha'] == profile['target_source_sha'] and json.loads(data['schema-heads.json']) == profile['to_schema_heads'],
            'UPGRADE_INSTALLATION_PIN_MISMATCH')
    return profile, sha(raw)


def current_image_catalog_query(directory):
    """Переиспользует закреплённый запрос metadata без подстановки входных значений."""
    catalog = (directory / 'managed-kubernetes-catalog.sql').read_bytes().rstrip()
    query = (directory / 'current-image-upgrade-catalog.sql').read_bytes()
    marker = b'/* KODEX_MANAGED_KUBERNETES_CATALOG */'
    require(catalog.endswith(b';') and query.count(marker) == 1, 'UPGRADE_SCHEMA_QUERY_REJECTED')
    return query.replace(marker, catalog[:-1])


def schema_proof(state, mode, version):
    """Исполняет закреплённый READ ONLY proof и exact validator без чтения пароля или DSN."""
    directory = Path(__file__).resolve().parent.parent / 'release'
    require(mode in ('plain', 'backup'), 'UPGRADE_SCHEMA_PROFILE_REJECTED')
    require(type(version) is int, 'UPGRADE_SCHEMA_PATH_REJECTED')
    exact_catalog = EXACT_CATALOG_PROOFS.get(version)
    if exact_catalog is not None:
        query = current_image_catalog_query(directory)
    elif version == WORKFLOW_FILE_PROVENANCE_SCHEMA:
        require(mode == 'backup', 'UPGRADE_SCHEMA_PATH_REJECTED')
        query_file = 'workflow-file-provenance-backup-migration.sql'
        validator_file = 'workflow-file-provenance-migration-contract.mjs'
        function = 'validWorkflowFileProvenanceComposedPostcondition'
    else:
        require(version in FORWARD_CONTRACTS, 'UPGRADE_SCHEMA_PATH_REJECTED')
        _, prefix, validator = FORWARD_CONTRACTS[version]
        query_file = prefix + ('backup-' if mode == 'backup' else '') + 'migration-postcondition.sql'
        validator_file = 'control-plane-immutable-migration.mjs'
        function = validator + ('Backup' if mode == 'backup' else '') + 'MigrationPostcondition'
    if exact_catalog is None:
        query = (directory / query_file).read_bytes()
    kubeconfig = ['--kubeconfig', str(state.kubeconfig)] if state.kubeconfig is not None else []
    result = subprocess.run(['kubectl', *kubeconfig, '--context', state.context, '--request-timeout=15s', '-n', 'kodex-system',
                             'exec', '-i', 'kodex-postgresql-0', '--', 'psql', '-XqAt', '-U', 'postgres', '-d', 'control_plane',
                             '-v', 'ON_ERROR_STOP=1'], input=query, capture_output=True, timeout=25)
    require(result.returncode == 0 and len(result.stdout) <= 1 << 20, 'UPGRADE_SCHEMA_CATALOG_REJECTED')
    if exact_catalog is not None:
        history, catalog = exact_catalog
        expected = {
            'database': 'control_plane',
            'readOnly': 'on',
            'serverVersionNum': 180003,
            'gooseVersion': version,
            'historySHA256': history,
            'catalogSHA256': catalog[mode],
            'publicSequenceSafe': True,
        }
        # Сравнение точного JSON от PostgreSQL исключает ложное совпадение bool/int.
        observed = json.loads(result.stdout, object_pairs_hook=completion.unique_object)
        require(json.dumps(observed, sort_keys=True) == json.dumps(expected, sort_keys=True),
                'UPGRADE_SCHEMA_CATALOG_REJECTED')
        return sha(result.stdout)
    verifier = ("import {" + function + " as valid} from './" + validator_file + "';"
                "let raw='';for await(const chunk of process.stdin)raw+=chunk;if(!valid(JSON.parse(raw)))process.exit(1);")
    checked = subprocess.run(['node', '--input-type=module', '-e', verifier], cwd=directory,
                             input=result.stdout, capture_output=True, timeout=10)
    require(checked.returncode == 0, 'UPGRADE_SCHEMA_CATALOG_REJECTED')
    return sha(result.stdout)


def verify_apply(state, resources, receipt, *, adoption_dossier=None, adoption_phase=None):
    """До первой rollout mutation проверяет genuine composite receipt, cluster/Jobs и exact target catalog."""
    require_web_only_target(resources)
    if isinstance(receipt, dict) and receipt.get('origin') == completion.ADOPTION_ORIGIN:
        from bootstrap_migration_rollout import verify_apply as verify_adoption
        return verify_adoption(state, resources, receipt, adoption_dossier, adoption_phase)
    require(adoption_dossier is None and adoption_phase is None, 'MIGRATED_ROLLOUT_RECEIPT_REQUIRED')
    require(isinstance(receipt, dict) and receipt.get('origin') in (ORIGIN, IMAGE_ORIGIN), 'UPGRADE_COMPLETION_ORIGIN_REQUIRED')
    profile, _ = render_profile(resources)
    require(receipt['origin'] == (IMAGE_ORIGIN if profile['schema'] == IMAGE_SCHEMA else ORIGIN),
            'UPGRADE_COMPLETION_ORIGIN_REQUIRED')
    completion.verify_render_pin(receipt, sha(render_bytes(resources)))
    from authority_registry import verify_upgrade_preconditions
    verify_upgrade_preconditions(state, resources)
    completion.verify(state, resources, receipt)
    proof = schema_proof(state, profile['schema_profile'], profile['to_schema_heads']['control-plane'])
    if profile['to_schema_heads']['control-plane'] in EXACT_CATALOG_PROOFS:
        require(proof == receipt['evidence']['schema_proof_sha256'], 'UPGRADE_SCHEMA_PROOF_DRIFT')
    completion.verify(state, resources, receipt)
    verify_upgrade_preconditions(state, resources)
    return {'status': 'SAME_SCHEMA_UPGRADE_APPLY_VERIFIED' if receipt['origin'] == IMAGE_ORIGIN else 'FORWARD_UPGRADE_APPLY_VERIFIED',
            'schema_proof_sha256': proof, 'effects_replayed': False}


def migration_execution(state, expected, actual):
    """Требует один настоящий terminal Job-owned Pod, неизменённый spec и фактический image digest."""
    pods = json.loads(state.call(['-n', 'kodex-system', 'get', 'pods', '-l', 'job-name=' + MIGRATION, '-o', 'json']))['items']
    require(len(pods) == 1, 'UPGRADE_MIGRATION_POD_REQUIRED')
    pod = pods[0]
    require(pod.get('metadata', {}).get('namespace') == 'kodex-system' and completion.uuid_value(pod['metadata'].get('uid')) and
            any(o.get('kind') == 'Job' and o.get('uid') == actual['metadata']['uid'] and o.get('controller') is True
                for o in pod['metadata'].get('ownerReferences', [])) and pod.get('status', {}).get('phase') == 'Succeeded',
            'UPGRADE_MIGRATION_EXECUTION_REJECTED')
    wanted = expected['spec']['template']['spec']
    observed = copy.deepcopy(pod['spec'])
    if 'nodeName' not in wanted:
        require(isinstance(observed.pop('nodeName', None), str), 'UPGRADE_MIGRATION_NODE_REQUIRED')
    if 'priority' not in wanted and observed.get('priority') == 0: observed.pop('priority')
    if 'tolerations' not in wanted:
        tolerations = observed.pop('tolerations', [])
        allowed = [{'key': 'node.kubernetes.io/' + key, 'operator': 'Exists', 'effect': 'NoExecute', 'tolerationSeconds': 300}
                   for key in ('not-ready', 'unreachable')]
        require(all(t in allowed for t in tolerations) and len(tolerations) <= 2, 'UPGRADE_MIGRATION_TOLERATION_DRIFT')
    require(normalized_pod(wanted, observed) == wanted, 'UPGRADE_MIGRATION_POD_SPEC_DRIFT')
    initial = pod['status'].get('initContainerStatuses', [])
    require({c['name'] for c in wanted.get('initContainers', [])} == {s.get('name') for s in initial} and
            len(initial) == len(wanted.get('initContainers', [])) and
            all(s.get('state', {}).get('terminated', {}).get('exitCode') == 0 for s in initial),
            'UPGRADE_MIGRATION_INIT_NOT_COMPLETED')
    containers = wanted['containers']
    statuses = pod['status'].get('containerStatuses', [])
    require(len(containers) == len(statuses) == 1 and containers[0]['name'] == statuses[0].get('name') == 'migrate' and
            re.fullmatch(r'[^\s@]+@sha256:[a-f0-9]{64}', containers[0]['image']) and
            statuses[0].get('imageID', '').split('@')[-1] == containers[0]['image'].split('@')[-1] and
            statuses[0].get('state', {}).get('terminated', {}).get('exitCode') == 0, 'UPGRADE_MIGRATION_IMAGE_NOT_EXECUTED')
    return pod['metadata']['uid'], containers[0]['image'].split('@')[-1]


def capture(state, resources, previous_resources, previous_receipt, previous_receipt_sha256, *,
            image_render_inputs=None):
    """Сохраняет прежние effects; только forward требует отдельно наблюдённую новую миграцию."""
    profile, profile_digest = render_profile(resources)
    image_only = profile['schema'] == IMAGE_SCHEMA
    require(image_render_inputs is not None, 'UPGRADE_IMAGE_RENDER_INPUTS_REQUIRED')
    previous_raw, target_raw = image_render_inputs
    prepared = render_bytes(prepare(previous_raw, target_raw, profile))
    require(prepared == render_bytes(resources) and decode_render(previous_raw) == previous_resources,
            'UPGRADE_PREPARED_RENDER_DRIFT')
    if previous_receipt['origin'] == ORIGIN and 'prepared_render_sha256' not in previous_receipt['evidence']:
        require(previous_raw == render_bytes(previous_resources), 'UPGRADE_PREVIOUS_RENDER_DRIFT')
    else:
        completion.verify_render_pin(previous_receipt, sha(previous_raw))
    if previous_receipt['origin'] not in completion.ORIGINS[2:]:
        require(release_materializer.resolve(previous_resources)[1] is None and not any(
            r.get('kind') == 'ConfigMap' and r['metadata']['name'].startswith('kodex-bootstrap-upgrade-')
            for r in previous_resources), 'UPGRADE_PREVIOUS_COMPLETION_REQUIRED')
    rows = completion.receipt_rows(previous_resources, previous_receipt, previous_upgrade=True)
    require(completion.hex_value(previous_receipt_sha256) and
            installation(previous_resources).get('source.sha') == profile['previous_source_sha'] and
            json.loads(installation(previous_resources)['schema-heads.json']) == profile['from_schema_heads'],
            'UPGRADE_PREVIOUS_INSTALLATION_DRIFT')
    state.discover(resources)
    require(completion.identity(state) == {k: previous_receipt[k] for k in ('cluster_uid', 'namespace_uid')},
            'UPGRADE_CLUSTER_IDENTITY_MISMATCH')
    old, new = completion.desired_jobs(previous_resources), completion.desired_jobs(resources)
    if image_only:
        return capture_images(state, resources, previous_resources, previous_receipt, previous_receipt_sha256,
                              profile, profile_digest, old, new, rows, sha(prepared))
    result = []
    for name in PRESERVED:
        require(completion.fingerprint(old[name]) == completion.fingerprint(new[name]) == rows[name]['desired_sha256'],
                'UPGRADE_PRESERVED_COMPLETION_DRIFT')
        actual = state.get(new[name])
        if actual is not None:
            require(completion.successful(actual) and actual['metadata']['uid'] == rows[name]['job_uid'] and
                    seal(actual) == rows[name]['observed_seal'], 'UPGRADE_PRESERVED_JOB_DRIFT')
            verify_resource(new[name], actual)
        result.append(copy.deepcopy(rows[name]))
    expected = new[MIGRATION]
    migration_contract(expected)
    actual = state.get(expected)
    require(actual is not None and completion.successful(actual) and completion.uuid_value(actual['metadata'].get('uid')) and
            actual['metadata']['uid'] != rows[MIGRATION]['job_uid'] and expected['spec']['backoffLimit'] == 0,
            'UPGRADE_NEW_MIGRATION_NOT_OBSERVED')
    require(not actual['metadata'].get('deletionTimestamp') and not actual['status'].get('terminating') and
            not actual['status'].get('failed') and
            sum(c.get('type') == 'Complete' and c.get('status') == 'True' for c in actual['status'].get('conditions', [])) == 1,
            'UPGRADE_MIGRATION_NOT_TERMINAL')
    verify_resource(expected, actual)
    pod_uid, image_digest = migration_execution(state, expected, actual)
    verify_schemas(state, resources)
    proof_digest = schema_proof(state, profile['schema_profile'], profile['to_schema_heads']['control-plane'])
    again = state.get(expected)
    require(again is not None and again['metadata']['uid'] == actual['metadata']['uid'] and seal(again) == seal(actual) and
            again['status'] == actual['status'] and migration_execution(state, expected, again) == (pod_uid, image_digest),
            'UPGRADE_MIGRATION_READBACK_CHANGED')
    completed = actual.get('status', {}).get('completionTime')
    require(isinstance(completed, str), 'UPGRADE_MIGRATION_COMPLETION_TIME_REQUIRED')
    result.append({'name': MIGRATION, 'job_uid': actual['metadata']['uid'], 'desired_sha256': completion.fingerprint(expected),
                   'observed_seal': seal(actual), 'completion_time': completed})
    receipt = completion.envelope(state, result, ORIGIN, {'previous_receipt_sha256': previous_receipt_sha256,
        'previous_render_sha256': profile['previous_render_sha256'], 'upgrade_profile_sha256': profile_digest,
        'prepared_render_sha256': sha(prepared),
        'migration_job_uid': actual['metadata']['uid'], 'migration_pod_uid': pod_uid,
        'migration_image_digest': image_digest.removeprefix('sha256:'), 'schema_proof_sha256': proof_digest})
    require(all(receipt[name] == previous_receipt[name] for name in ('cluster_uid', 'namespace_uid')),
            'UPGRADE_CLUSTER_IDENTITY_MISMATCH')
    completion.verify_jobs(state, resources, receipt)
    return receipt


def capture_images(state, resources, previous_resources, previous_receipt, previous_digest,
                   profile, profile_digest, old, new, rows, prepared_render_sha256):
    """Переносит настоящий receipt всех пяти effects: только чтение, без нового Job/Pod или migration UID."""
    completion.verify(state, previous_resources, previous_receipt, previous_upgrade=True)
    require(all(completion.fingerprint(old[name]) == completion.fingerprint(new[name]) == rows[name]['desired_sha256']
                for name in completion.JOBS), 'UPGRADE_PRESERVED_COMPLETION_DRIFT')
    # Проверяем target и повторно читаем identities после native catalog proof.
    verify_schemas(state, resources)
    proof = schema_proof(state, profile['schema_profile'], profile['to_schema_heads']['control-plane'])
    completion.verify(state, previous_resources, previous_receipt, previous_upgrade=True)
    result = completion.envelope(state, [copy.deepcopy(rows[name]) for name in completion.JOBS], IMAGE_ORIGIN,
        {'previous_receipt_sha256': previous_digest, 'previous_render_sha256': profile['previous_render_sha256'],
         'upgrade_profile_sha256': profile_digest, 'schema_proof_sha256': proof,
         'prepared_render_sha256': prepared_render_sha256})
    require(all(result[name] == previous_receipt[name] for name in ('cluster_uid', 'namespace_uid')),
            'UPGRADE_CLUSTER_IDENTITY_MISMATCH')
    return result


def write_new(path, raw):
    """Не перезаписывает неизвестный результат; файлы operator evidence остаются private0600."""
    require(path.is_absolute() and path.parent.resolve() == path.parent and path.parent.stat().st_mode & 0o077 == 0,
            'UPGRADE_PRIVATE_DIRECTORY_REQUIRED')
    descriptor = os.open(path, os.O_WRONLY | os.O_CREAT | os.O_EXCL | os.O_NOFOLLOW, 0o600)
    with os.fdopen(descriptor, 'wb') as stream: stream.write(raw)


def main():
    """prepare — render; capture и verify-apply проверяют реальный migration effect только чтением."""
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument('mode', choices=('prepare', 'capture', 'verify-apply'))
    for flag in ('profile', 'previous-render', 'target-render', 'render', 'previous-receipt', 'output'):
        parser.add_argument('--' + flag, type=Path)
    parser.add_argument('--previous-receipt-sha256')
    parser.add_argument('--context')
    parser.add_argument('--kubeconfig', type=Path)
    parser.add_argument('--migration-adoption-dossier', type=Path)
    parser.add_argument('--migration-adoption-phase', choices=('begin', 'commit', 'readback'))
    completion.add_arguments(parser)
    args = parser.parse_args()
    try:
        if args.mode == 'verify-apply':
            require(args.render is not None and args.context and
                    all(v is None for v in (args.profile, args.previous_render, args.target_render, args.previous_receipt,
                                           args.previous_receipt_sha256, args.output)), 'UPGRADE_APPLY_ARGUMENTS_REQUIRED')
            receipt = completion.from_arguments(args)
            require(isinstance(receipt, dict) and receipt.get('origin') in (ORIGIN, IMAGE_ORIGIN, completion.ADOPTION_ORIGIN),
                    'UPGRADE_COMPLETION_ORIGIN_REQUIRED')
            require((receipt['origin'] == completion.ADOPTION_ORIGIN) ==
                    (args.migration_adoption_dossier is not None and args.migration_adoption_phase is not None)
                    and ((args.migration_adoption_dossier is None) == (args.migration_adoption_phase is None)),
                    'MIGRATED_ROLLOUT_EXPLICIT_SCOPE_REQUIRED')
            require(receipt['origin'] != completion.ADOPTION_ORIGIN or
                    (args.kubeconfig is not None and args.migration_adoption_dossier.is_absolute()),
                    'MIGRATED_ROLLOUT_EXPLICIT_SCOPE_REQUIRED')
            raw = completion.private_bytes(args.render, 8 << 20)
            completion.verify_render_pin(receipt, sha(raw))
            resources = decode_render(raw)
            state = State(args.context, args.kubeconfig);state.discover(resources)
            print(json.dumps(verify_apply(state, resources, receipt,
                adoption_dossier=args.migration_adoption_dossier, adoption_phase=args.migration_adoption_phase)))
            return
        require(args.previous_render is not None and args.output is not None and
                args.bootstrap_completion_receipt is None and args.bootstrap_completion_sha256 is None and
                not args.allow_reconciled_bootstrap_completion and
                args.migration_adoption_dossier is None and args.migration_adoption_phase is None,
                'UPGRADE_PREPARATION_ARGUMENTS_REQUIRED')
        previous_raw = completion.private_bytes(args.previous_render, 8 << 20)
        if args.mode == 'prepare':
            require(args.profile is not None and args.target_render is not None and args.render is None and
                    args.previous_receipt is None and args.previous_receipt_sha256 is None and args.context is None and
                    args.kubeconfig is None,
                    'UPGRADE_PREPARE_ARGUMENTS_REQUIRED')
            profile = json.loads(completion.private_bytes(args.profile, 16384), object_pairs_hook=completion.unique_object)
            resources = prepare(previous_raw, completion.private_bytes(args.target_render, 8 << 20), profile)
            write_new(args.output, render_bytes(resources))
        else:
            require(args.render is not None and args.previous_receipt is not None and args.previous_receipt_sha256 and
                    args.context and args.profile is None, 'UPGRADE_CAPTURE_ARGUMENTS_REQUIRED')
            raw = completion.private_bytes(args.render, 8 << 20)
            resources = decode_render(raw)
            require(args.target_render is not None, 'UPGRADE_IMAGE_RENDER_INPUTS_REQUIRED')
            require(raw == render_bytes(resources), 'UPGRADE_PREPARED_RENDER_DRIFT')
            image_render_inputs = (previous_raw, completion.private_bytes(args.target_render, 8 << 20))
            previous = completion.load(args.previous_receipt, args.previous_receipt_sha256, True, previous_upgrade=True)
            state = State(args.context, args.kubeconfig)
            receipt = capture(state, resources, decode_render(previous_raw), previous, args.previous_receipt_sha256,
                              image_render_inputs=image_render_inputs)
            write_new(args.output, (json.dumps(receipt, sort_keys=True) + '\n').encode())
    except (Rejected, ValueError, TypeError, KeyError, OSError, subprocess.SubprocessError, yaml.YAMLError):
        raise SystemExit('Bootstrap upgrade rejected') from None


if __name__ == '__main__':
    main()
